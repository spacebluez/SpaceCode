// Package agent 承载单轮闭环编排——请求#1（带工具）→ 收集工具调用 → 执行 → 回灌 → 请求#2（续答）→ 停。
// 只依赖 llm、tool、conversation，不 import 具体 SDK，保持协议无关。
package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"spacecode/internal/conversation"
	"spacecode/internal/llm"
	"spacecode/internal/tool"
)

// Phase 工具事件阶段。
type Phase int

const (
	PhaseStart Phase = iota // 工具开始执行
	PhaseEnd                // 工具执行完毕
)

// ToolEvent 一次工具调用的开始/结束（供 TUI 渲染工具行与结果摘要）。
type ToolEvent struct {
	Name    string // 工具名
	Args    string // 参数预览（用于 ● name(args)）
	Phase   Phase  // 开始或结束
	Result  string // PhaseEnd：结果摘要
	IsError bool   // PhaseEnd：是否错误
}

// Event 单轮闭环对外事件流元素，TUI 据非零字段分派渲染。
type Event struct {
	Text string     // 文本增量（preamble 或最终答复）
	Tool *ToolEvent // 工具调用开始/结束
	Done bool       // 本轮结束
	Err  error      // 出错（不中断会话）
}

// Agent 持有 provider 与注册中心，执行单轮闭环。
type Agent struct {
	provider llm.Provider
	registry *tool.Registry
}

// New 创建一个 Agent。
func New(p llm.Provider, r *tool.Registry) *Agent {
	return &Agent{provider: p, registry: r}
}

// Run 执行单轮闭环，返回事件 channel（调用方用 waitForEvent 泵消费）。
func (a *Agent) Run(ctx context.Context, conv *conversation.Conversation) <-chan Event {
	ch := make(chan Event)

	go func() {
		defer close(ch)

		defs := a.registry.Definitions()

		// ── 请求 #1：发送消息（带工具定义） ──
		preamble, calls, err := a.streamOnce(ctx, conv.Messages(), defs, ch)
		if err != nil {
			ch <- Event{Err: err}
			return
		}

		// 无工具调用 → 纯文本回合，与 ch02 等价
		if len(calls) == 0 {
			conv.AddAssistant(preamble)
			ch <- Event{Done: true}
			return
		}

		// ── 有工具调用：记录 assistant 回合（含工具调用）──
		conv.AddAssistantWithToolCalls(preamble, calls)

		// ── 顺序执行每个工具调用 ──
		results := make([]llm.ToolResult, 0, len(calls))
		for _, tc := range calls {
			// 发送工具开始事件
			ch <- Event{Tool: &ToolEvent{
				Name:  tc.Name,
				Args:  argsPreview(tc.Input),
				Phase: PhaseStart,
			}}

			// 执行（带超时）
			tctx, cancel := context.WithTimeout(ctx, tool.DefaultTimeout)
			result := a.registry.Execute(tctx, tc.Name, tc.Input)
			cancel()

			// 发送工具结束事件
			ch <- Event{Tool: &ToolEvent{
				Name:    tc.Name,
				Args:    argsPreview(tc.Input),
				Phase:   PhaseEnd,
				Result:  result.Content,
				IsError: result.IsError,
			}}

			results = append(results, llm.ToolResult{
				ToolCallID: tc.ID,
				Content:    result.Content,
				IsError:    result.IsError,
			})
		}

		// ── 回灌工具结果 ──
		conv.AddToolResults(results)

		// ── 请求 #2：续答（仍传工具定义，但忽略返回的工具调用）──
		final, _, err := a.streamOnce(ctx, conv.Messages(), defs, ch)
		if err != nil {
			ch <- Event{Err: err}
			return
		}

		// 空最终答复用占位提示（避免空 assistant 回合破坏后续请求）
		if final == "" {
			final = "（本轮工具调用已完成）"
		}

		conv.AddAssistant(final)
		ch <- Event{Done: true}
	}()

	return ch
}

// streamOnce 发起一次流式请求，转发 Text 增量到 ch，返回累积的完整文本与工具调用。
// 出错时返回 error，调用方负责发送 Event{Err}，不在此函数内发送（保持错误处理一致）。
func (a *Agent) streamOnce(
	ctx context.Context,
	msgs []llm.Message,
	defs []llm.ToolDefinition,
	ch chan<- Event,
) (text string, calls []llm.ToolCall, err error) {
	stream := a.provider.Stream(ctx, msgs, defs)

	for evt := range stream {
		switch {
		case evt.Err != nil:
			return "", nil, evt.Err
		case len(evt.ToolCalls) > 0:
			calls = evt.ToolCalls
		case evt.Done:
			return text, calls, nil
		case evt.Text != "":
			ch <- Event{Text: evt.Text}
			text += evt.Text
		}
	}

	return text, calls, nil
}

// argsPreview 从工具调用的 JSON 参数中提取简短预览串。
func argsPreview(input json.RawMessage) string {
	if len(input) == 0 {
		return ""
	}
	var m map[string]any
	if err := json.Unmarshal(input, &m); err != nil {
		// JSON 解析失败，展示原始字符串的前 80 字符
		s := string(input)
		if len(s) > 80 {
			s = s[:80] + "…"
		}
		return s
	}

	// 取前两个参数的键值对，截短显示
	parts := make([]string, 0, 2)
	count := 0
	for k, v := range m {
		if count >= 2 {
			break
		}
		valStr := fmt.Sprintf("%v", v)
		if len(valStr) > 40 {
			valStr = valStr[:40] + "…"
		}
		parts = append(parts, fmt.Sprintf("%s=%s", k, valStr))
		count++
	}

	result := strings.Join(parts, ", ")
	if len(m) > 2 {
		result += ", …"
	}
	return result
}
