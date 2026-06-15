package llm

import (
	"context"

	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"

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
func (p *openaiProvider) Stream(ctx context.Context, msgs []Message) <-chan StreamEvent {
	ch := make(chan StreamEvent)

	go func() {
		defer close(ch)

		// 构造消息列表：首条为 system prompt，后续为历史消息
		chatMessages := make([]openai.ChatCompletionMessageParamUnion, 0, len(msgs)+1)
		chatMessages = append(chatMessages, openai.SystemMessage(prompt.SystemPrompt))

		for _, m := range msgs {
			switch m.Role {
			case "user":
				chatMessages = append(chatMessages, openai.UserMessage(m.Content))
			case "assistant":
				chatMessages = append(chatMessages, openai.AssistantMessage(m.Content))
			}
		}

		// 构造请求选项
		var opts []option.RequestOption
		opts = append(opts, option.WithAPIKey(p.cfg.APIKey))
		if p.cfg.BaseURL != "" {
			opts = append(opts, option.WithBaseURL(p.cfg.BaseURL))
		}

		// 构造请求参数（注：openai SDK v3 thinking 需通过 reasoning_effort 设置，
		// 但 plan 规定 thinking 仅 anthropic 生效，此处忽略）
		client := openai.NewClient(opts...)
		stream := client.Chat.Completions.NewStreaming(ctx, openai.ChatCompletionNewParams{
			Model:    p.cfg.Model,
			Messages: chatMessages,
		})

		// 遍历流事件
		for stream.Next() {
			// 检查 ctx 是否已取消
			select {
			case <-ctx.Done():
				return
			default:
			}

			chunk := stream.Current()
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

		// 正常结束
		ch <- StreamEvent{Done: true}
	}()

	return ch
}
