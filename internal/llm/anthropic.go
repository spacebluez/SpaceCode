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
// 思考增量内部丢弃；通过 channel 吐出文本增量/结束/错误。
func (p *anthropicProvider) Stream(ctx context.Context, msgs []Message) <-chan StreamEvent {
	ch := make(chan StreamEvent)

	go func() {
		defer close(ch)

		// 构造消息参数
		messageParams := make([]anthropic.MessageParam, 0, len(msgs))
		for _, m := range msgs {
			block := anthropic.NewTextBlock(m.Content)
			switch m.Role {
			case "user":
				messageParams = append(messageParams, anthropic.NewUserMessage(block))
			case "assistant":
				messageParams = append(messageParams, anthropic.NewAssistantMessage(block))
			}
		}

		// 构造请求参数
		params := anthropic.MessageNewParams{
			Model:     p.cfg.Model,
			MaxTokens: int64(4096),
			Messages:  messageParams,
			System:    []anthropic.TextBlockParam{{Text: prompt.SystemPrompt}},
		}

		// 开启扩展思考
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

		// 遍历流事件
		for stream.Next() {
			// 检查 ctx 是否已取消
			select {
			case <-ctx.Done():
				return
			default:
			}

			event := stream.Current()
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

		// 正常结束
		ch <- StreamEvent{Done: true}
	}()

	return ch
}
