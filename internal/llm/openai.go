package llm

import (
	"context"
	"encoding/json"

	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"github.com/openai/openai-go/v3/packages/param"
	"github.com/openai/openai-go/v3/shared"

	"spacecode/internal/config"
	"spacecode/internal/prompt"
)

// openaiProvider 封装 openai-go/v3，实现 Provider 接口。
type openaiProvider struct {
	cfg config.ProviderConfig
}

func (p *openaiProvider) Name() string { return p.cfg.Name }

func (p *openaiProvider) Model() string { return p.cfg.Model }

// Stream 发起一轮流式对话。注入内置 system prompt（通过首条 SystemMessage）；
// thinking 字段忽略（OpenAI reasoning 不经 chat completions 返回正文）。
// tools 注入工具定义（为空表示纯文本对话）；systemSuffix 非空时拼接到 system prompt 之后。
func (p *openaiProvider) Stream(ctx context.Context, msgs []Message, tools []ToolDefinition, systemSuffix string) <-chan StreamEvent {
	ch := make(chan StreamEvent)

	go func() {
		defer close(ch)

		// 构造消息列表：首条为 system prompt，后续为历史消息
		chatMessages := toOpenAIMessages(msgs, systemSuffix)

		// 构造请求选项
		var opts []option.RequestOption
		opts = append(opts, option.WithAPIKey(p.cfg.APIKey))
		if p.cfg.BaseURL != "" {
			opts = append(opts, option.WithBaseURL(p.cfg.BaseURL))
		}

		// 构造请求参数
		params := openai.ChatCompletionNewParams{
			Model:         p.cfg.Model,
			Messages:      chatMessages,
			StreamOptions: openai.ChatCompletionStreamOptionsParam{IncludeUsage: openai.Bool(true)},
		}

		// 注入工具定义
		if len(tools) > 0 {
			params.Tools = toOpenAITools(tools)
		}

		client := openai.NewClient(opts...)
		stream := client.Chat.Completions.NewStreaming(ctx, params)

		// 用 SDK 累加器收集完整消息，用于流结束后提取工具调用
		acc := openai.ChatCompletionAccumulator{}

		// 遍历流事件
		for stream.Next() {
			// 检查 ctx 是否已取消
			select {
			case <-ctx.Done():
				return
			default:
			}

			chunk := stream.Current()

			// 累加到 acc
			acc.AddChunk(chunk)

			if len(chunk.Choices) > 0 {
				content := chunk.Choices[0].Delta.Content
				if content != "" {
					ch <- StreamEvent{Text: content}
				}
			}
		}

		// 流结束后的错误处理
		if err := stream.Err(); err != nil {
			ch <- StreamEvent{Err: err}
			return
		}

		// 检查是否模型请求工具调用
		hasToolCalls := len(acc.Choices) > 0 && len(acc.Choices[0].Message.ToolCalls) > 0
		if hasToolCalls {
			calls := make([]ToolCall, 0, len(acc.Choices[0].Message.ToolCalls))
			for _, tc := range acc.Choices[0].Message.ToolCalls {
				// ChatCompletionMessageToolCallUnion 的 Function 是直接字段
				name := tc.Function.Name
				args := tc.Function.Arguments
				if name != "" {
					// 空 arguments 归一为 {}（某些兼容端点可能给空串）
					if args == "" {
						args = "{}"
					}
					calls = append(calls, ToolCall{
						ID:    tc.ID,
						Name:  name,
						Input: json.RawMessage(args),
					})
				}
			}
			if len(calls) > 0 {
				ch <- StreamEvent{ToolCalls: calls}
			}
		}

		// 上抛本轮 token 用量
		if acc.Usage.PromptTokens > 0 || acc.Usage.CompletionTokens > 0 {
			ch <- StreamEvent{Usage: &Usage{
				InputTokens:  int64(acc.Usage.PromptTokens),
				OutputTokens: int64(acc.Usage.CompletionTokens),
			}}
		}

		// 正常结束
		ch <- StreamEvent{Done: true}
	}()

	return ch
}

// toOpenAIMessages 将协议无关消息转换为 openai SDK 消息参数列表。
// 支持 user/assistant/tool 三种角色，含工具调用与工具结果回灌。
// systemSuffix 非空时拼接到内置 SystemPrompt 之后。
func toOpenAIMessages(msgs []Message, systemSuffix string) []openai.ChatCompletionMessageParamUnion {
	result := make([]openai.ChatCompletionMessageParamUnion, 0, len(msgs)+1)
	// 首条为 system prompt（suffix 非空时拼接）
	sysText := prompt.SystemPrompt
	if systemSuffix != "" {
		sysText = prompt.SystemPrompt + "\n\n" + systemSuffix
	}
	result = append(result, openai.SystemMessage(sysText))

	for _, m := range msgs {
		switch m.Role {
		case RoleUser:
			result = append(result, openai.UserMessage(m.Content))
		case RoleAssistant:
			if len(m.ToolCalls) > 0 {
				// 手工构造带工具调用的 assistant 消息
				toolCallParams := make([]openai.ChatCompletionMessageToolCallUnionParam, 0, len(m.ToolCalls))
				for _, tc := range m.ToolCalls {
					param := openai.ChatCompletionMessageToolCallUnionParam{
						OfFunction: &openai.ChatCompletionMessageFunctionToolCallParam{
							ID: tc.ID,
							Function: openai.ChatCompletionMessageFunctionToolCallFunctionParam{
								Name:      tc.Name,
								Arguments: string(tc.Input),
							},
						},
					}
					toolCallParams = append(toolCallParams, param)
				}
				asst := openai.ChatCompletionAssistantMessageParam{
					ToolCalls: toolCallParams,
				}
				if m.Content != "" {
					asst.Content.OfString = param.NewOpt(m.Content)
				}
				result = append(result, openai.ChatCompletionMessageParamUnion{OfAssistant: &asst})
			} else {
				result = append(result, openai.AssistantMessage(m.Content))
			}
		case RoleTool:
			for _, tr := range m.ToolResults {
				result = append(result, openai.ToolMessage(tr.Content, tr.ToolCallID))
			}
		}
	}
	return result
}

// toOpenAITools 将协议无关工具定义转换为 openai SDK 工具参数。
func toOpenAITools(tools []ToolDefinition) []openai.ChatCompletionToolUnionParam {
	result := make([]openai.ChatCompletionToolUnionParam, 0, len(tools))
	for _, d := range tools {
		tool := openai.ChatCompletionFunctionTool(
			shared.FunctionDefinitionParam{
				Name:        d.Name,
				Description: openai.String(d.Description),
				Parameters:  shared.FunctionParameters(d.InputSchema),
			},
		)
		result = append(result, tool)
	}
	return result
}
