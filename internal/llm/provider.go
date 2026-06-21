// Package llm 定义协议无关的 LLM 调用接口与数据类型。
// anthropic 与 openai 适配器各自实现 Provider 接口，上层不感知协议差异。
package llm

import (
	"context"
	"encoding/json"
	"fmt"

	"spacecode/internal/config"
)

// System 承载系统提示的两段内容。
// Stable 为可缓存的稳定系统提示（工具定义 + 稳定模块），Environment 为不缓存的环境信息段。
type System struct {
	Stable      string // 可缓存：装配好的稳定系统提示
	Environment string // 不缓存：环境信息段
}

// Request 承载一轮 Stream 调用的全部入参。
type Request struct {
	Messages []Message        // 持久对话历史（不含本轮 reminder）
	Tools    []ToolDefinition // 本轮工具集（普通=全量 / 规划=只读）
	System   System           // 稳定系统提示 + 环境段
	Reminder string           // 本轮 system-reminder 内容（已含标签；空=不注入）
}

// 消息角色常量
const (
	RoleUser      = "user"
	RoleAssistant = "assistant"
	RoleTool      = "tool" // 携带工具执行结果的回合
)

// ToolCall 协议无关地承载模型发起的一次工具调用（流式拼接完成后）。
type ToolCall struct {
	ID    string          // provider 侧调用 id；回灌结果时配对
	Name  string          // 工具名（注册中心按名查找）
	Input json.RawMessage // 拼接完成的 JSON 参数
}

// ToolResult 协议无关地承载一次工具执行结果。
type ToolResult struct {
	ToolCallID string // 对应 ToolCall.ID
	Content    string // 执行产出（成功内容或结构化错误文本）
	IsError    bool   // 是否为错误结果
}

// ToolDefinition 注册中心导出的协议无关工具定义。
type ToolDefinition struct {
	Name        string         // 工具名称
	Description string         // 给模型的用途说明
	InputSchema map[string]any // 完整 JSON Schema 对象：type/properties/required
}

// Message 表示一条对话消息，角色为 user、assistant 或 tool。
type Message struct {
	Role        string       // 角色：user | assistant | tool
	Content     string       // 文本内容（assistant 可空，当 ToolCalls 非空时）
	ToolCalls   []ToolCall   // 仅 assistant：本回合请求的工具调用
	ToolResults []ToolResult // 仅 tool：工具执行结果（一条消息可含多个）
}

// Usage 协议无关地承载一轮请求的 token 用量。
type Usage struct {
	InputTokens  int64 // 本轮请求输入（含完整历史）token 数
	OutputTokens int64 // 本轮响应输出 token 数
	CacheWrite   int64 // Anthropic: cache_creation_input_tokens；OpenAI: 恒 0（自动缓存无写计数）
	CacheRead    int64 // Anthropic: cache_read_input_tokens；OpenAI: prompt_tokens_details.cached_tokens
}

// StreamEvent 是流式对话过程中产生的单个事件。
// 五态语义：
//   - Text 非空：文本增量
//   - ToolCalls 非空：本轮模型请求执行这些工具（Done 之前发出）
//   - Usage 非空：本轮 token 用量（Done 之前一次性发出）
//   - Done 为 true：本轮正常结束
//   - Err 非空：出错（与 Done 互斥）
type StreamEvent struct {
	Text      string     // 文本增量
	ToolCalls []ToolCall // 非空：本轮模型请求执行这些工具
	Usage     *Usage     // 非空：本轮 token 用量（Done 之前一次性发出）
	Done      bool       // 本轮正常结束
	Err       error      // 出错（与 Done 互斥）
}

// Provider 是协议无关的 LLM 调用接口。
// 实现者负责装配协议请求、分离缓存/消息通道、解析用量、注入 reminder。
type Provider interface {
	// Name 返回 provider 的可读名称（用于状态栏左侧）。
	Name() string
	// Model 返回当前使用的模型名（用于状态栏右侧）。
	Model() string
	// Stream 发起一轮流式对话。req 承载全部入参：对话历史、工具定义、系统提示两段、reminder。
	// ctx 取消即终止流。
	Stream(ctx context.Context, req Request) <-chan StreamEvent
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
