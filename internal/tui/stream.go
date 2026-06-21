package tui

import (
	"context"
	"fmt"
	"time"

	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"spacecode/internal/agent"
	"spacecode/internal/conversation"
	"spacecode/internal/llm"
)

// streamMsg 将 agent.Event 包装为 bubbletea 消息。
type streamMsg agent.Event

// waitForEvent 返回一个 Cmd，从 channel 中读取一个事件并包装为 streamMsg。
// channel 关闭时，返回一个 Done=true 的空事件。
func waitForEvent(ch <-chan agent.Event) tea.Cmd {
	return func() tea.Msg {
		evt, ok := <-ch
		if !ok {
			return streamMsg{Done: true}
		}
		return streamMsg(evt)
	}
}

// updateStreaming 处理流式状态的 Update。
func (m *Model) updateStreaming(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		return m, cmd

	case streamMsg:
		// 错误：提交错误块到 scrollback，回空闲
		if msg.Err != nil {
			errBlock := "✗ 错误: " + msg.Err.Error()
			m.state = stateIdle
			m.curTool = nil
			if m.cancel != nil {
				m.cancel()
			}
			return m, tea.Sequence(
				tea.Println(errBlock),
				tea.Println(""),
			)
		}

		// 工具调用开始
		if msg.Tool != nil && msg.Tool.Phase == agent.PhaseStart {
			// 若已有 preamble 文本，先提交到 scrollback
			if m.curReply.Len() > 0 {
				preamble := m.curReply.String()
				m.curReply.Reset()
				// preamble 作为普通文本提交（不渲染 markdown，保持简洁）
				return m, tea.Sequence(
					tea.Println(preamble),
					waitForEvent(m.events),
				)
			}
			// 记录当前工具
			m.curTool = &toolDisplay{name: msg.Tool.Name, args: msg.Tool.Args}
			return m, waitForEvent(m.events)
		}

		// 工具调用结束
		if msg.Tool != nil && msg.Tool.Phase == agent.PhaseEnd {
			toolLine := toolLine(msg.Tool.Name, msg.Tool.Args)
			resultSummary := toolResultSummary(msg.Tool.Result, msg.Tool.IsError)

			m.curTool = nil

			// 用 tea.Sequence 保证工具行 → 结果摘要顺序
			return m, tea.Sequence(
				tea.Println(toolLine),
				tea.Println(resultSummary),
				waitForEvent(m.events),
			)
		}

		// 本轮正常结束
		if msg.Done {
			reply := m.curReply.String()
			elapsed := time.Since(m.turnStart)

			rendered, err := m.renderer.Render(reply)
			if err != nil {
				rendered = reply
			}

			elapsedLine := fmt.Sprintf("── 耗时 %s ──", elapsed.Round(time.Second))
			fullBlock := rendered + "\n" + elapsedLine

			m.conv.AddAssistant(reply)
			m.curReply.Reset()
			m.curTool = nil
			m.state = stateIdle

			return m, tea.Sequence(
				tea.Println(fullBlock),
				tea.Println(""),
			)
		}

		// 文本增量
		if msg.Text != "" {
			m.curReply.WriteString(msg.Text)
			return m, waitForEvent(m.events)
		}

		return m, waitForEvent(m.events)
	}

	return m, nil
}

// toolLine 构造 Claude Code 风格的单行工具调用展示：● name(args)。
func toolLine(name, args string) string {
	dot := lipgloss.NewStyle().
		Foreground(lipgloss.Color("6")). // 青色
		Bold(true).
		Render("●")
	nameStyle := lipgloss.NewStyle().
		Foreground(lipgloss.Color("10")). // 亮绿
		Bold(true).
		Render(name)

	if args != "" {
		argsStyle := lipgloss.NewStyle().
			Foreground(lipgloss.Color("15")). // 亮白
			Render("(" + args + ")")
		return fmt.Sprintf(" %s %s%s", dot, nameStyle, argsStyle)
	}
	return fmt.Sprintf(" %s %s", dot, nameStyle)
}

// toolResultSummary 构造工具结果摘要行，缩进显示，过长截断。
// isError 时用红色提示。
func toolResultSummary(result string, isError bool) string {
	prefix := "  ⎿ "
	style := lipgloss.NewStyle().Foreground(lipgloss.Color("8")) // 灰色
	if isError {
		style = lipgloss.NewStyle().Foreground(lipgloss.Color("1")) // 红色
	}

	// UI 截断 ~8 行
	lines := splitLinesForUI(result, 8)
	text := ""
	for i, line := range lines {
		if i > 0 {
			text += "\n"
		}
		text += line
	}

	return style.Render(prefix + text)
}

// splitLinesForUI 按行截断文本，最多显示 maxLines 行。
func splitLinesForUI(s string, maxLines int) []string {
	if s == "" {
		return []string{""}
	}
	lines := make([]string, 0)
	for _, ch := range s {
		if ch == '\n' {
			lines = append(lines, "")
		}
	}
	// 简化版：用 rune 扫描
	start := 0
	for i, ch := range s {
		if ch == '\n' {
			lines = append(lines, s[start:i])
			start = i + 1
		}
		if len(lines) >= maxLines {
			break
		}
	}
	if start < len(s) && len(lines) < maxLines {
		lines = append(lines, s[start:])
	}
	if len(lines) >= maxLines {
		lines = append(lines, "…")
	}
	return lines
}

// viewStreaming 渲染流式状态的动态区域。
func (m *Model) viewStreaming() string {
	elapsed := time.Since(m.turnStart)
	spinnerView := m.spinner.View()

	// 进行中指示行
	var statusLabel string
	if m.curTool != nil {
		statusLabel = fmt.Sprintf("%s %s(%s) 执行中… (%s)", spinnerView, m.curTool.name, m.curTool.args, elapsed.Round(time.Second))
	} else {
		statusLabel = fmt.Sprintf("%s 正在思考… (%s)", spinnerView, elapsed.Round(time.Second))
	}

	// 当前回复（纯文本逐字）
	reply := m.curReply.String()

	// 等待中的输入区占位（青色边框，清晰可见）
	inputArea := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(lipgloss.Color("6")).
		Width(m.width - 4).
		Render("⏳ 等待回复中...")

	// 状态栏
	statusBar := renderStatusBar(m.provider, m.width)

	return lipgloss.JoinVertical(
		lipgloss.Top,
		statusLabel,
		"",
		reply,
		"",
		inputArea,
		statusBar,
	)
}

// agentLegacyStream 当 registry 为空时，回退为纯文本流，包装为 agent.Event。
func agentLegacyStream(ctx context.Context, prov llm.Provider, conv *conversation.Conversation) <-chan agent.Event {
	ch := make(chan agent.Event)
	go func() {
		defer close(ch)
		stream := prov.Stream(ctx, conv.Messages(), nil)
		for evt := range stream {
			switch {
			case evt.Err != nil:
				ch <- agent.Event{Err: evt.Err}
				return
			case evt.Done:
				ch <- agent.Event{Done: true}
				return
			case evt.Text != "":
				ch <- agent.Event{Text: evt.Text}
			}
		}
	}()
	return ch
}

// renderStatusBar 渲染底部状态栏：左 provider 名，右 model 名。
func renderStatusBar(p llm.Provider, width int) string {
	if p == nil {
		return ""
	}
	left := p.Name()
	right := p.Model()

	barStyle := lipgloss.NewStyle().
		Background(lipgloss.Color("8")).  // 暗灰色背景
		Foreground(lipgloss.Color("15")). // 亮白文字
		Width(width)

	leftLen := lipgloss.Width(left)
	rightLen := lipgloss.Width(right)
	gap := width - leftLen - rightLen
	if gap < 1 {
		gap = 1
	}

	return barStyle.Render(left + lipgloss.NewStyle().Width(gap).Render(" ") + right)
}

// viewIdle 渲染空闲状态的动态区域。
func (m *Model) viewIdle() string {
	inputArea := lipgloss.NewStyle().
		Width(m.width - 4).
		Border(lipgloss.RoundedBorder()).
		BorderForeground(lipgloss.Color("6")).
		Render(m.textarea.View())
	statusBar := renderStatusBar(m.provider, m.width)
	return lipgloss.JoinVertical(lipgloss.Top, "", inputArea, statusBar)
}
