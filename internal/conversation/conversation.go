// Package conversation 维护单次会话内的多轮对话历史（user/assistant 交替）。
package conversation

import "spacecode/internal/llm"

// Conversation 在进程内维护完整对话历史。
// 不持久化，程序退出后历史丢弃。
type Conversation struct {
	messages []llm.Message
}

// AddUser 追加一条用户消息到历史。
func (c *Conversation) AddUser(text string) {
	c.messages = append(c.messages, llm.Message{Role: "user", Content: text})
}

// AddAssistant 追加一条助手消息到历史。
func (c *Conversation) AddAssistant(text string) {
	c.messages = append(c.messages, llm.Message{Role: "assistant", Content: text})
}

// Messages 返回对话历史的只读副本。
func (c *Conversation) Messages() []llm.Message {
	cp := make([]llm.Message, len(c.messages))
	copy(cp, c.messages)
	return cp
}

// AddAssistantWithToolCalls 追加一条带工具调用的助手消息。
func (c *Conversation) AddAssistantWithToolCalls(text string, calls []llm.ToolCall) {
	c.messages = append(c.messages, llm.Message{
		Role:      llm.RoleAssistant,
		Content:   text,
		ToolCalls: calls,
	})
}

// AddToolResults 追加一条工具结果消息。
func (c *Conversation) AddToolResults(results []llm.ToolResult) {
	c.messages = append(c.messages, llm.Message{
		Role:        llm.RoleTool,
		ToolResults: results,
	})
}

// Len 返回当前消息数量。
func (c *Conversation) Len() int {
	return len(c.messages)
}

// LastRole 返回最后一条消息的角色；空历史返回 ""。
func (c *Conversation) LastRole() string {
	if len(c.messages) == 0 {
		return ""
	}
	return c.messages[len(c.messages)-1].Role
}
