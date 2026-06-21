package llm

import (
	"context"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/option"

	"spacecode/internal/config"
	"spacecode/internal/prompt"
)

// anthropicProvider 封装 anthropic-sdk-go，实现 Provider 接口。
type anthropicProvider struct {
	client  *anthropic.MessageService
	cfg     config.ProviderConfig
	baseURL string
}

func (p *anthropicProvider) Name() string { return p.cfg.Name }

func (p *anthropicProvider) Model() string { return p.cfg.Model }

// Stream 发起一轮流式对话。注入内置 system prompt 与 thinking 配置；
// 思考增量内部丢弃；通过 channel 吐出文本增量/工具调用/用量/结束/错误。
// tools 注入工具定义（为空表示纯文本对话）；systemSuffix 非空时拼接到 system prompt 之后。
func (p *anthropicProvider) Stream(ctx context.Context, msgs []Message, tools []ToolDefinition, systemSuffix string) <-chan StreamEvent {
	ch := make(chan StreamEvent)

	go func() {
		defer close(ch)

		// 构造消息参数
		messageParams := toAnthropicMessages(msgs)

		// 构造请求参数
		params := anthropic.MessageNewParams{
			Model:     p.cfg.Model,
			MaxTokens: int64(4096),
			Messages:  messageParams,
			System:    []anthropic.TextBlockParam{{Text: effectiveSystem(systemSuffix)}},
		}

		// 注入工具定义
		if len(tools) > 0 {
			params.Tools = toAnthropicTools(tools)
		}

		// 开启扩展思考（仅纯文本/首次请求；续答不启用，避免 thinking signature 问题）
		if p.cfg.Thinking {
			params.Thinking = anthropic.ThinkingConfigParamOfEnabled(4096)
		}

		// 构造请求选项
		var opts []option.RequestOption
		opts = append(opts, option.WithAPIKey(p.cfg.APIKey))
		if p.cfg.BaseURL != "" {
			opts = append(opts, option.WithBaseURL(p.cfg.BaseURL))
		}

		// 发起流式请求
		client := anthropic.NewClient(opts...)
		stream := client.Messages.NewStreaming(ctx, params)

		// 用 SDK 累加器收集完整消息，用于流结束后提取工具调用
		acc := anthropic.Message{}

		// 遍历流事件
		for stream.Next() {
			// 检查 ctx 是否已取消
			select {
			case <-ctx.Done():
				return
			default:
			}

			event := stream.Current()

			// 累加到 acc（用于最终解析工具调用）
			if err := acc.Accumulate(event); err != nil {
				ch <- StreamEvent{Err: err}
				return
			}

			// 提取文本增量用于实时显示
			switch e := event.AsAny().(type) {
			case anthropic.ContentBlockDeltaEvent:
				switch delta := e.Delta.AsAny().(type) {
				case anthropic.TextDelta:
					if delta.Text != "" {
						ch <- StreamEvent{Text: delta.Text}
					}
				case anthropic.ThinkingDelta:
					// 思考增量丢弃，不发送
				}
			}
		}

		// 流结束后的错误处理
		if err := stream.Err(); err != nil {
			ch <- StreamEvent{Err: err}
			return
		}

		// 检查是否模型请求工具调用
		if acc.StopReason == anthropic.StopReasonToolUse {
			calls := make([]ToolCall, 0)
			for _, block := range acc.Content {
				switch variant := block.AsAny().(type) {
				case anthropic.ToolUseBlock:
					calls = append(calls, ToolCall{
						ID:    variant.ID,
						Name:  variant.Name,
						Input: variant.Input,
					})
				}
			}
			if len(calls) > 0 {
				ch <- StreamEvent{ToolCalls: calls}
			}
		}

		// 上抛本轮 token 用量
		if acc.Usage.InputTokens > 0 || acc.Usage.OutputTokens > 0 {
			ch <- StreamEvent{Usage: &Usage{
				InputTokens:  int64(acc.Usage.InputTokens),
				OutputTokens: int64(acc.Usage.OutputTokens),
			}}
		}

		// 正常结束
		ch <- StreamEvent{Done: true}
	}()

	return ch
}

// toAnthropicMessages 将协议无关消息转换为 anthropic SDK 消息参数列表。
// 支持 user/assistant/tool 三种角色，含工具调用与工具结果回灌。
func toAnthropicMessages(msgs []Message) []anthropic.MessageParam {
	result := make([]anthropic.MessageParam, 0, len(msgs))
	for _, m := range msgs {
		switch m.Role {
		case RoleUser:
			block := anthropic.NewTextBlock(m.Content)
			result = append(result, anthropic.NewUserMessage(block))
		case RoleAssistant:
			// 构造内容块列表：文本块 + 工具调用块
			blocks := make([]anthropic.ContentBlockParamUnion, 0, 1+len(m.ToolCalls))
			if m.Content != "" {
				blocks = append(blocks, anthropic.NewTextBlock(m.Content))
			}
			for _, tc := range m.ToolCalls {
				// 将 JSON 参数解析为 any 传给 SDK
				blocks = append(blocks, anthropic.NewToolUseBlock(tc.ID, tc.Input, tc.Name))
			}
			result = append(result, anthropic.NewAssistantMessage(blocks...))
		case RoleTool:
			// 工具结果回灌：每个 ToolResult 成为一个 block，全部放进一条 user 消息
			blocks := make([]anthropic.ContentBlockParamUnion, 0, len(m.ToolResults))
			for _, tr := range m.ToolResults {
				blocks = append(blocks, anthropic.NewToolResultBlock(tr.ToolCallID, tr.Content, tr.IsError))
			}
			result = append(result, anthropic.NewUserMessage(blocks...))
		}
	}
	return result
}

// toAnthropicTools 将协议无关工具定义转换为 anthropic SDK 工具参数。
func toAnthropicTools(tools []ToolDefinition) []anthropic.ToolUnionParam {
	result := make([]anthropic.ToolUnionParam, 0, len(tools))
	for _, d := range tools {
		tool := anthropic.ToolParam{
			Name:        d.Name,
			Description: anthropic.String(d.Description),
			InputSchema: anthropic.ToolInputSchemaParam{
				Properties: d.InputSchema["properties"],
				Required:   toStringSlice(d.InputSchema["required"]),
			},
		}
		result = append(result, anthropic.ToolUnionParam{OfTool: &tool})
	}
	return result
}

// toStringSlice 将 interface{} 的切片转为 []string。
func toStringSlice(v any) []string {
	if v == nil {
		return nil
	}
	arr, ok := v.([]any)
	if !ok {
		return nil
	}
	result := make([]string, 0, len(arr))
	for _, item := range arr {
		if s, ok := item.(string); ok {
			result = append(result, s)
		}
	}
	return result
}

// effectiveSystem 根据 systemSuffix 拼接最终的 system prompt。
// suffix 为空时返回内置 SystemPrompt；非空时拼接 "\n\n" + suffix。
func effectiveSystem(suffix string) string {
	if suffix == "" {
		return prompt.SystemPrompt
	}
	return prompt.SystemPrompt + "\n\n" + suffix
}
