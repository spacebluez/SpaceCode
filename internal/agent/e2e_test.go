package agent

import (
	"context"
	"testing"
	"time"

	"spacecode/internal/config"
	"spacecode/internal/conversation"
	"spacecode/internal/llm"
	"spacecode/internal/permission"
	"spacecode/internal/tool"
)

func TestE2EDeepSeekToolCall(t *testing.T) {
	cfg := config.ProviderConfig{
		Name: "DeepSeek", Protocol: "openai",
		APIKey: "sk-79a8df678228440294e138262c068a6c",
		Model:  "deepseek-chat", BaseURL: "https://api.deepseek.com/v1",
	}

	prov, err := llm.New(cfg)
	if err != nil {
		t.Fatal(err)
	}

	reg := tool.NewDefaultRegistry()
	t.Logf("工具数: %d", len(reg.Definitions()))

	// 用强提示让模型调用工具
	msgs := []llm.Message{
		{Role: "user", Content: "请用 read_file 工具读取 /root/zmz/github/SpaceCode/docs/tool_doc/spec.md 的前3行。"},
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	req := llm.Request{
		Messages: msgs,
		Tools:    reg.Definitions(),
		System:   llm.System{},
	}
	stream := prov.Stream(ctx, req)

	textCount := 0
	toolCount := 0
	for evt := range stream {
		switch {
		case evt.Err != nil:
			t.Errorf("ERROR: %v", evt.Err)
			return
		case len(evt.ToolCalls) > 0:
			toolCount++
			for _, tc := range evt.ToolCalls {
				t.Logf("✅ 工具调用: %s(%s)", tc.Name, string(tc.Input))
			}
		case evt.Done:
			t.Logf("Done. 文本事件: %d, 工具调用: %d", textCount, toolCount)
		case evt.Text != "":
			textCount++
			if textCount <= 3 {
				t.Logf("文本增量: %q", evt.Text)
			}
		}
	}

	if toolCount == 0 {
		t.Error("❌ 模型没有返回工具调用")
	}
}

func TestE2EAgentFullLoop(t *testing.T) {
	cfg := config.ProviderConfig{
		Name: "DeepSeek", Protocol: "openai",
		APIKey: "sk-79a8df678228440294e138262c068a6c",
		Model:  "deepseek-chat", BaseURL: "https://api.deepseek.com/v1",
	}

	prov, err := llm.New(cfg)
	if err != nil {
		t.Fatal(err)
	}

	reg := tool.NewDefaultRegistry()
	eng, _ := permission.NewEngine(t.TempDir())
	agent := New(prov, reg, "test", eng)
	conv := &conversation.Conversation{}
	conv.AddUser("请用 read_file 工具读取 docs/tool_doc/spec.md 的前3行，然后告诉我文件标题是什么。")

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	events := agent.Run(ctx, conv, permission.ModeDefault)

	eventCount := 0
	hasTool := false
	hasFinalText := false
	var finalText string

	for evt := range events {
		eventCount++
		switch {
		case evt.Err != nil:
			t.Errorf("ERROR: %v", evt.Err)
			return
		case evt.Tool != nil && evt.Tool.Phase == PhaseStart:
			hasTool = true
			t.Logf("🔧 开始: %s(%s)", evt.Tool.Name, evt.Tool.Args)
		case evt.Tool != nil && evt.Tool.Phase == PhaseEnd:
			// 截断长结果
			result := evt.Tool.Result
			if len(result) > 120 {
				result = result[:120] + "..."
			}
			t.Logf("🔧 结束: %s → %s (IsError=%v)", evt.Tool.Name, result, evt.Tool.IsError)
		case evt.Done:
			t.Logf("✅ Done (总事件: %d)", eventCount)
		case evt.Text != "":
			finalText += evt.Text
			if len(finalText) > 200 {
				hasFinalText = true
			}
		}
	}

	if len(finalText) > 0 {
		hasFinalText = true
	}
	t.Logf("最终答复 (%d chars): %s", len(finalText), finalText[:min(len(finalText), 200)])

	// 验收
	if !hasTool {
		t.Error("❌ 没有工具调用事件")
	}
	if !hasFinalText {
		t.Error("❌ 没有最终文本答复")
	}

	// 验证 conv 结构
	msgs := conv.Messages()
	t.Logf("对话历史: %d 条消息", len(msgs))
	for i, m := range msgs {
		t.Logf("  [%d] role=%s content=%q toolcalls=%d toolresults=%d",
			i, m.Role, m.Content[:min(len(m.Content), 60)], len(m.ToolCalls), len(m.ToolResults))
	}
}
