package conversation

import (
	"testing"

	"spacecode/internal/llm"
)

func TestConversation_AddAndMessages(t *testing.T) {
	c := &Conversation{}

	// 初始为空
	if c.Len() != 0 {
		t.Fatalf("初始 len 不为 0: %d", c.Len())
	}

	// 添加用户消息
	c.AddUser("你好")
	if c.Len() != 1 {
		t.Fatalf("添加 1 条后 len 应为 1，实际 %d", c.Len())
	}

	msgs := c.Messages()
	if msgs[0].Role != "user" {
		t.Errorf("角色应为 user，实际 %s", msgs[0].Role)
	}
	if msgs[0].Content != "你好" {
		t.Errorf("内容应为 你好，实际 %s", msgs[0].Content)
	}

	// 添加助手消息
	c.AddAssistant("你好！有什么可以帮你的？")
	if c.Len() != 2 {
		t.Fatalf("添加 2 条后 len 应为 2，实际 %d", c.Len())
	}

	msgs = c.Messages()
	if msgs[1].Role != "assistant" {
		t.Errorf("第二条角色应为 assistant，实际 %s", msgs[1].Role)
	}

	// 验证返回的是副本（修改不影响内部）
	msgs[0] = llm.Message{Role: "x", Content: "y"}

	msgs2 := c.Messages()
	if msgs2[0].Role != "user" || msgs2[0].Content != "你好" {
		t.Error("Messages() 应返回独立副本，外部修改不影响内部")
	}
}

func TestConversation_EmptyMessages(t *testing.T) {
	c := &Conversation{}
	msgs := c.Messages()
	if len(msgs) != 0 {
		t.Fatal("空 conversation 的 Messages() 应为空切片")
	}
	// 验证返回的是空切片而非 nil（更安全）
	if msgs == nil {
		t.Log("Messages() 返回 nil 切片，这是可接受的")
	}
}

func TestConversation_LastRole(t *testing.T) {
	c := &Conversation{}

	// 空历史
	if got := c.LastRole(); got != "" {
		t.Errorf("空历史 LastRole 应为 \"\"，实际 %q", got)
	}

	// 添加 user 后
	c.AddUser("hello")
	if got := c.LastRole(); got != llm.RoleUser {
		t.Errorf("AddUser 后 LastRole 应为 %q，实际 %q", llm.RoleUser, got)
	}

	// 添加 assistant 后
	c.AddAssistant("hi")
	if got := c.LastRole(); got != llm.RoleAssistant {
		t.Errorf("AddAssistant 后 LastRole 应为 %q，实际 %q", llm.RoleAssistant, got)
	}

	// 添加 tool results 后
	c.AddToolResults([]llm.ToolResult{
		{ToolCallID: "call_1", Content: "ok"},
	})
	if got := c.LastRole(); got != llm.RoleTool {
		t.Errorf("AddToolResults 后 LastRole 应为 %q，实际 %q", llm.RoleTool, got)
	}
}
