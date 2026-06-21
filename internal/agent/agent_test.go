package agent

import (
	"context"
	"encoding/json"
	"testing"

	"spacecode/internal/conversation"
	"spacecode/internal/llm"
	"spacecode/internal/tool"
)

// fakeProvider 实现 llm.Provider，按预置脚本返回流事件。
type fakeProvider struct {
	name    string
	model   string
	script  []fakeResponse // 第 N 次 Stream 调用返回第 N 条
	callIdx int
}

type fakeResponse struct {
	texts     []string       // 依次发出的文本增量
	toolCalls []llm.ToolCall // Done 前发出的工具调用
	err       error          // 若非空，直接返回错误
}

func (p *fakeProvider) Name() string  { return p.name }
func (p *fakeProvider) Model() string { return p.model }

func (p *fakeProvider) Stream(ctx context.Context, msgs []llm.Message, tools []llm.ToolDefinition) <-chan llm.StreamEvent {
	ch := make(chan llm.StreamEvent)
	go func() {
		defer close(ch)

		if p.callIdx >= len(p.script) {
			ch <- llm.StreamEvent{Done: true}
			return
		}
		resp := p.script[p.callIdx]
		p.callIdx++

		if resp.err != nil {
			ch <- llm.StreamEvent{Err: resp.err}
			return
		}

		for _, t := range resp.texts {
			select {
			case <-ctx.Done():
				return
			default:
			}
			ch <- llm.StreamEvent{Text: t}
		}

		if len(resp.toolCalls) > 0 {
			ch <- llm.StreamEvent{ToolCalls: resp.toolCalls}
		}

		ch <- llm.StreamEvent{Done: true}
	}()
	return ch
}

// TestAgent_SingleTurnWithTool 端到端：模型调用工具 → 执行 → 结果回灌 → 最终答复（AC8）。
func TestAgent_SingleTurnWithTool(t *testing.T) {
	// 创建一个 echo 工具用于测试
	reg := tool.NewRegistry()
	reg.Register(&echoTool{})

	// 脚本：
	//   请求#1：发出一点 preamble "Let me check..."，然后调用 echo 工具
	//   请求#2：拿到工具结果后给出最终答复 "The result is: hello"
	prov := &fakeProvider{name: "test", model: "test", script: []fakeResponse{
		{
			texts: []string{"Let", " me", " check..."},
			toolCalls: []llm.ToolCall{{
				ID:    "call_1",
				Name:  "echo",
				Input: json.RawMessage(`{"message":"hello"}`),
			}},
		},
		{
			texts: []string{"The result is: ", "hello"},
		},
	}}

	agent := New(prov, reg)
	conv := &conversation.Conversation{}
	conv.AddUser("echo hello")

	ctx := context.Background()
	events := agent.Run(ctx, conv)

	var got []Event
	for evt := range events {
		got = append(got, evt)
	}

	// 验证事件序列
	if len(got) == 0 {
		t.Fatal("应该产生事件")
	}

	// 应该有文本增量、工具开始、工具结束、文本增量、Done
	hasToolStart := false
	hasToolEnd := false
	hasFinalText := false
	hasDone := false

	for _, evt := range got {
		switch {
		case evt.Tool != nil && evt.Tool.Phase == PhaseStart:
			hasToolStart = true
			if evt.Tool.Name != "echo" {
				t.Errorf("工具名应为 echo，实际 %s", evt.Tool.Name)
			}
		case evt.Tool != nil && evt.Tool.Phase == PhaseEnd:
			hasToolEnd = true
			if evt.Tool.Result != "hello" {
				t.Errorf("工具结果应为 'hello'，实际 %q", evt.Tool.Result)
			}
		case evt.Done:
			hasDone = true
		case evt.Text != "":
			// 第二段文本是最终答复
			hasFinalText = true
		}
	}

	if !hasToolStart {
		t.Error("应有工具开始事件")
	}
	if !hasToolEnd {
		t.Error("应有工具结束事件")
	}
	if !hasFinalText {
		t.Error("应有最终文本答复")
	}
	if !hasDone {
		t.Error("应有 Done 事件")
	}

	// 验证 conv 末尾为 assistant 文本
	msgs := conv.Messages()
	if len(msgs) < 4 {
		t.Fatalf("conv 应至少有 4 条消息（user, assistant+toolcalls, tool_results, assistant），实际 %d", len(msgs))
	}
	last := msgs[len(msgs)-1]
	if last.Role != llm.RoleAssistant {
		t.Errorf("最后一条消息角色应为 assistant，实际 %s", last.Role)
	}
	if last.Content == "" {
		t.Error("最后一条 assistant 消息不应为空")
	}
}

// TestAgent_SingleTurnLimit 验证单轮上限：请求#2 若仍返回工具调用，忽略不执行（AC9）。
func TestAgent_SingleTurnLimit(t *testing.T) {
	reg := tool.NewRegistry()
	reg.Register(&echoTool{})

	// 脚本：两次请求都返回工具调用
	prov := &fakeProvider{name: "test", model: "test", script: []fakeResponse{
		{
			texts: []string{"preamble"},
			toolCalls: []llm.ToolCall{{
				ID:    "call_1",
				Name:  "echo",
				Input: json.RawMessage(`{"message":"first"}`),
			}},
		},
		{
			texts: []string{"final"},
			toolCalls: []llm.ToolCall{{
				ID:    "call_2",
				Name:  "echo",
				Input: json.RawMessage(`{"message":"second"}`),
			}},
		},
	}}

	agent := New(prov, reg)
	conv := &conversation.Conversation{}
	conv.AddUser("test")

	ctx := context.Background()
	events := agent.Run(ctx, conv)

	var got []Event
	for evt := range events {
		got = append(got, evt)
	}

	// 应该只执行了第一轮工具，第二轮工具被忽略
	toolStarts := 0
	for _, evt := range got {
		if evt.Tool != nil && evt.Tool.Phase == PhaseStart {
			toolStarts++
		}
	}
	if toolStarts != 1 {
		t.Errorf("应只执行 1 轮工具（单轮上限），实际执行了 %d 轮", toolStarts)
	}

	// conv 不应包含 call_2
	msgs := conv.Messages()
	for _, m := range msgs {
		for _, tc := range m.ToolCalls {
			if tc.ID == "call_2" {
				t.Error("conv 不应包含第二轮工具调用 call_2")
			}
		}
	}
}

// echoTool 是一个简单的测试工具，回显输入的消息。
type echoTool struct{}

func (t *echoTool) Name() string        { return "echo" }
func (t *echoTool) Description() string { return "回显输入" }

func (t *echoTool) Parameters() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"message": map[string]any{
				"type":        "string",
				"description": "要回显的消息",
			},
		},
		"required": []any{"message"},
	}
}

func (t *echoTool) Execute(ctx context.Context, args json.RawMessage) tool.Result {
	var m map[string]any
	if err := json.Unmarshal(args, &m); err != nil {
		return tool.Result{IsError: true, Content: err.Error()}
	}
	if msg, ok := m["message"].(string); ok {
		return tool.Result{Content: msg}
	}
	return tool.Result{Content: "ok"}
}
