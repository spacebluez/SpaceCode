// Package agent 承载 ReAct 循环编排——多轮迭代直到自然完成 / 上限 / 取消 / 连续未知工具 / 出错。
// 只依赖 llm、tool、conversation，不 import 具体 SDK，保持协议无关。
package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"spacecode/internal/conversation"
	"spacecode/internal/llm"
	"spacecode/internal/prompt"
	"spacecode/internal/tool"
)

// Phase 工具事件阶段。
type Phase int

const (
	PhaseStart Phase = iota // 工具开始执行
	PhaseEnd                // 工具执行完毕
)

// Usage 一轮请求的 token 用量（透传 llm.Usage 的语义，含缓存字段）。
type Usage struct {
	Input      int64 // 本轮请求输入 token 数
	Output     int64 // 本轮响应输出 token 数
	CacheWrite int64 // 缓存写入 token 数（Anthropic: cache_creation_input_tokens）
	CacheRead  int64 // 缓存读取 token 数（Anthropic: cache_read_input_tokens）
}

// Mode 区分普通模式与计划模式。
type Mode int

const (
	ModeNormal Mode = iota // 普通模式：全工具可用
	ModePlan               // 计划模式：仅只读工具
)

// 迭代、停止常量（内置，不可配）。
const (
	maxIterations        = 25 // 迭代上限兜底（F2）
	maxUnknownRun        = 3  // 连续「整轮只产生未知工具调用」的迭代数上限（F2）
	planReminderInterval = 4  // 规划模式提醒的完整版注入间隔轮数
)

// 停止/收尾提示文案——既作为 Event{Notice} 推给 UI，也作为 ensureAssistantTail 写入历史的兜底文本。
const (
	noticeMaxIter      = "（已达最大迭代轮数 25，自动停止；可继续发消息推进。）"
	noticeUnknownTools = "（连续多轮只请求到未注册的工具，自动停止。）"
	noticeStreamErr    = "（请求出错，本轮已中断。）"
	noticeCancelled    = "（已取消。）"
)

// ToolEvent 一次工具调用的开始/结束（供 TUI 渲染工具行与结果摘要）。
type ToolEvent struct {
	Name    string // 工具名
	Args    string // 参数预览（用于 ● name(args)）
	Phase   Phase  // 开始或结束
	Result  string // PhaseEnd：结果摘要
	IsError bool   // PhaseEnd：是否错误
}

// Event 对外事件流元素，消费者据非零字段分派渲染。
type Event struct {
	Text   string     // 模型文本增量（preamble 或最终答复）
	Tool   *ToolEvent // 工具调用开始/结束
	Usage  *Usage     // 本轮 token 用量（每轮 stream 结束后一次）
	Iter   int        // >0：进入第 Iter 轮迭代（进度提示）
	Notice string     // 系统提示（停止原因等），仅用于 UI 展示，不入对话历史
	Done   bool       // 本轮（整个 Loop）结束
	Err    error      // 出错（不中断会话）
}

// Agent 持有 provider 与注册中心，执行 ReAct 循环。
type Agent struct {
	provider llm.Provider
	registry *tool.Registry
	version  string // 应用版本（供环境段）
}

// New 创建一个 Agent。
func New(p llm.Provider, r *tool.Registry, version string) *Agent {
	return &Agent{provider: p, registry: r, version: version}
}

// Run 执行 Agent 循环，返回事件 channel；mode 决定工具集与 remind 策略。
func (a *Agent) Run(ctx context.Context, conv *conversation.Conversation, mode Mode) <-chan Event {
	ch := make(chan Event)

	go func() {
		defer close(ch)

		// 采集环境信息 + 装配稳定系统提示（所有模式一致）
		env := prompt.GatherEnvironment(a.version, a.provider.Model())
		sys := prompt.BuildSystemPrompt()

		// 按 mode 取工具集
		var defs []llm.ToolDefinition
		switch mode {
		case ModePlan:
			defs = a.registry.ReadOnlyDefinitions()
		case ModeNormal:
			defs = a.registry.Definitions()
		}

		unknownRun := 0

		for iter := 1; iter <= maxIterations; iter++ {
			// 进度事件（F9）；emit 失败（ctx 取消）→ finishCancelled
			if !emit(ctx, ch, Event{Iter: iter}) {
				finishCancelled(conv)
				return
			}

			// 计算本轮 reminder（仅规划模式注入）
			reminder := ""
			if mode == ModePlan {
				full := iter == 1 || (iter-1)%planReminderInterval == 0
				reminder = prompt.PlanReminder(full)
			}

			// 请求本轮
			text, calls, usage, ok := streamOnce(ctx, a.provider, conv.Messages(), sys, env.Render(), defs, reminder, ch)
			if !ok {
				if ctx.Err() != nil {
					// 用户取消
					finishCancelled(conv)
					return
				}
				// 流出错（Err 已在 streamOnce 内发出）
				ensureAssistantTail(conv, noticeStreamErr)
				return
			}

			// 上抛用量（含缓存字段）
			if usage != nil {
				emit(ctx, ch, Event{Usage: &Usage{
					Input:      usage.InputTokens,
					Output:     usage.OutputTokens,
					CacheWrite: usage.CacheWrite,
					CacheRead:  usage.CacheRead,
				}})
			}

			// 无工具调用 → 自然完成（F2-1）
			if len(calls) == 0 {
				conv.AddAssistant(ensureFinal(ch, text))
				emit(ctx, ch, Event{Done: true})
				return
			}

			// 有工具调用：记录 assistant 回合（含工具调用）
			conv.AddAssistantWithToolCalls(text, calls)

			// 统计未知工具：全部未注册才计数（F2-4）
			if allUnknown(a.registry, calls) {
				unknownRun++
			} else {
				unknownRun = 0
			}

			// 执行工具（保序分批并发，F5）
			results, completed := executeBatched(ctx, a.registry, calls, ch)
			// 无条件回灌（含已取消占位，F6）
			conv.AddToolResults(results)

			// 执行中被取消 → 最高优先级终止（跳过未知工具/迭代上限检查）
			if !completed {
				ensureAssistantTail(conv, noticeCancelled)
				return
			}

			// 连续未知工具达上限（F2-4）
			if unknownRun >= maxUnknownRun {
				emit(ctx, ch, Event{Notice: noticeUnknownTools})
				ensureAssistantTail(conv, noticeUnknownTools)
				emit(ctx, ch, Event{Done: true})
				return
			}
		}

		// 触达迭代上限（F2-2）
		emit(ctx, ch, Event{Notice: noticeMaxIter})
		ensureAssistantTail(conv, noticeMaxIter)
		emit(ctx, ch, Event{Done: true})
	}()

	return ch
}

// streamOnce 发起一次流式请求，转发 Text 增量到 ch，返回累积的完整文本、工具调用与 token 用量。
// ok=false 时，调用方据 ctx.Err() 区分取消 vs 流出错（Err 已在此函数内发送）。
func streamOnce(
	ctx context.Context,
	prov llm.Provider,
	msgs []llm.Message,
	sys string,
	envText string,
	defs []llm.ToolDefinition,
	reminder string,
	ch chan<- Event,
) (text string, calls []llm.ToolCall, usage *llm.Usage, ok bool) {
	req := llm.Request{
		Messages: msgs,
		Tools:    defs,
		System:   llm.System{Stable: sys, Environment: envText},
		Reminder: reminder,
	}
	stream := prov.Stream(ctx, req)

	for evt := range stream {
		switch {
		case evt.Err != nil:
			emit(ctx, ch, Event{Err: evt.Err})
			return "", nil, nil, false
		case evt.Usage != nil:
			usage = evt.Usage
		case len(evt.ToolCalls) > 0:
			calls = evt.ToolCalls
		case evt.Done:
			// ctx 取消检查（可能在 toolcalls 之后、done 之前取消）
			if ctx.Err() != nil {
				return "", nil, nil, false
			}
			return text, calls, usage, true
		case evt.Text != "":
			if !emit(ctx, ch, Event{Text: evt.Text}) {
				return "", nil, nil, false
			}
			text += evt.Text
		}
	}

	if ctx.Err() != nil {
		return "", nil, nil, false
	}
	return text, calls, usage, true
}

// executeBatched 保序分批并发执行工具调用（F5）。
// 连续只读并发执行，有副作用串行执行，保持模型给出的相对顺序。
// completed=false 表示执行过程中 ctx 被取消。
func executeBatched(
	ctx context.Context,
	reg *tool.Registry,
	calls []llm.ToolCall,
	ch chan<- Event,
) (results []llm.ToolResult, completed bool) {
	results = make([]llm.ToolResult, len(calls))
	i := 0

	for i < len(calls) {
		// 取消检查
		if ctx.Err() != nil {
			// 给未执行的调用填"已取消"结果
			for k := i; k < len(calls); k++ {
				if results[k].ToolCallID == "" {
					results[k] = llm.ToolResult{
						ToolCallID: calls[k].ID,
						Content:    noticeCancelled,
						IsError:    true,
					}
				}
			}
			return results, false
		}

		if reg.IsReadOnly(calls[i].Name) {
			// 只读工具：向前吃连续只读区间 [i, j)
			j := i + 1
			for j < len(calls) && reg.IsReadOnly(calls[j].Name) {
				j++
			}

			// 并发执行 [i, j) 内的只读工具
			// 先按序发送 Start 事件
			for k := i; k < j; k++ {
				if !emit(ctx, ch, Event{Tool: &ToolEvent{
					Name:  calls[k].Name,
					Args:  argsPreview(calls[k].Input),
					Phase: PhaseStart,
				}}) {
					// 给剩余未执行的填"已取消"
					for m := k; m < len(calls); m++ {
						if results[m].ToolCallID == "" {
							results[m] = llm.ToolResult{
								ToolCallID: calls[m].ID,
								Content:    noticeCancelled,
								IsError:    true,
							}
						}
					}
					return results, false
				}
			}

			var wg sync.WaitGroup
			for k := i; k < j; k++ {
				wg.Add(1)
				go func(idx int, tc llm.ToolCall) {
					defer wg.Done()
					tctx, cancel := context.WithTimeout(ctx, tool.DefaultTimeout)
					defer cancel()
					r := reg.Execute(tctx, tc.Name, tc.Input)
					results[idx] = llm.ToolResult{
						ToolCallID: tc.ID,
						Content:    r.Content,
						IsError:    r.IsError,
					}
				}(k, calls[k])
			}
			wg.Wait()

			// 按原始顺序发送 End 事件
			for k := i; k < j; k++ {
				emit(ctx, ch, Event{Tool: &ToolEvent{
					Name:    calls[k].Name,
					Args:    argsPreview(calls[k].Input),
					Phase:   PhaseEnd,
					Result:  results[k].Content,
					IsError: results[k].IsError,
				}})
			}

			i = j
		} else {
			// 有副作用工具：串行执行单个
			tc := calls[i]

			// 发送 Start 事件
			if !emit(ctx, ch, Event{Tool: &ToolEvent{
				Name:  tc.Name,
				Args:  argsPreview(tc.Input),
				Phase: PhaseStart,
			}}) {
				// 给剩余未执行的填"已取消"
				for m := i; m < len(calls); m++ {
					if results[m].ToolCallID == "" {
						results[m] = llm.ToolResult{
							ToolCallID: calls[m].ID,
							Content:    noticeCancelled,
							IsError:    true,
						}
					}
				}
				return results, false
			}

			tctx, cancel := context.WithTimeout(ctx, tool.DefaultTimeout)
			r := reg.Execute(tctx, tc.Name, tc.Input)
			cancel()

			results[i] = llm.ToolResult{
				ToolCallID: tc.ID,
				Content:    r.Content,
				IsError:    r.IsError,
			}

			// 发送 End 事件
			emit(ctx, ch, Event{Tool: &ToolEvent{
				Name:    tc.Name,
				Args:    argsPreview(tc.Input),
				Phase:   PhaseEnd,
				Result:  results[i].Content,
				IsError: results[i].IsError,
			}})

			i++
		}
	}

	return results, true
}

// allUnknown 判定 calls 中的工具是否全部未注册。全部未注册返回 true，否则 false。
func allUnknown(reg *tool.Registry, calls []llm.ToolCall) bool {
	for _, tc := range calls {
		if _, ok := reg.Get(tc.Name); ok {
			return false
		}
	}
	return true
}

// ensureFinal text 非空原样返回；为空则 emit 占位提示并返回占位文本。
func ensureFinal(ch chan<- Event, text string) string {
	if text == "" {
		ch <- Event{Text: "（本轮已完成）"}
		return "（本轮已完成）"
	}
	return text
}

// ensureAssistantTail 保证历史以 assistant 文本回合收尾。
func ensureAssistantTail(conv *conversation.Conversation, fallback string) {
	if conv.LastRole() != llm.RoleAssistant {
		conv.AddAssistant(fallback)
	}
}

// finishCancelled 取消路径统一收尾：ensureAssistantTail + 不 emit（ctx 已取消）。
func finishCancelled(conv *conversation.Conversation) {
	ensureAssistantTail(conv, noticeCancelled)
}

// emit 向 ch 发送事件，返回是否发送成功（false 表示 ctx 已取消）。
func emit(ctx context.Context, ch chan<- Event, e Event) bool {
	select {
	case ch <- e:
		return true
	case <-ctx.Done():
		return false
	}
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
