// Package llm 定义协议无关的 LLM 调用接口与数据类型。
// anthropic 与 openai 适配器各自实现 Provider 接口，上层不感知协议差异。
package llm

import (
	"context"
	"fmt"

	"spacecode/internal/config"
)

// Message 表示一条对话消息，角色为 user 或 assistant。
type Message struct {
	Role    string // "user" | "assistant"
	Content string
}

// StreamEvent 是流式对话过程中产生的单个事件。
// Text、Done、Err 三者互斥：正常增量时 Text 非空；本轮结束时 Done 为 true；
// 出错时 Err 非空。
type StreamEvent struct {
	Text string // 文本增量
	Done bool   // 本轮正常结束
	Err  error  // 出错（与 Done 互斥）
}

// Provider 是协议无关的 LLM 调用接口。
// 实现者负责注入 system prompt、处理 thinking 配置、迭代 SDK 流。
type Provider interface {
	// Name 返回 provider 的可读名称（用于状态栏左侧）。
	Name() string
	// Model 返回当前使用的模型名（用于状态栏右侧）。
	Model() string
	// Stream 发起一轮流式对话。内部注入内置 system prompt 与 thinking 配置；
	// 思考增量内部丢弃；通过 channel 吐出文本增量/结束/错误。
	// ctx 取消即终止流。
	Stream(ctx context.Context, msgs []Message) <-chan StreamEvent
}

// New 根据配置构造对应的 Provider 适配器。
func New(cfg config.ProviderConfig) (Provider, error) {
	switch cfg.Protocol {
	case "anthropic":
		return &anthropicProvider{cfg: cfg}, nil
	case "openai":
		return &openaiProvider{cfg: cfg}, nil
	default:
		return nil, fmt.Errorf("未知协议: %s", cfg.Protocol)
	}
}
