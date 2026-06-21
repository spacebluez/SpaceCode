package tui

import (
	"context"
	"fmt"
	"strings"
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
		// Err：流错误 → 提交错误块到 scrollback，finishTurn
		if msg.Err != nil {
			errBlock := "✗ 错误: " + msg.Err.Error()
			m.finishTurn()
			return m, tea.Sequence(
				tea.Println(errBlock),
				tea.Println(""),
			)
		}

		// Tool 事件
		if msg.Tool != nil {
			return m.handleToolEvent(msg.Tool)
		}

		// Usage：累加累计 token 用量
		if msg.Usage != nil {
			m.usageIn += msg.Usage.Input
			m.usageOut += msg.Usage.Output
			return m, waitForEvent(m.events)
		}

		// Iter：记录当前轮次
		if msg.Iter > 0 {
			m.iter = msg.Iter
			return m, waitForEvent(m.events)
		}

		// Notice：系统提示（灰色）
		if msg.Notice != "" {
			noticeLine := "  " + msg.Notice
			return m, tea.Sequence(
				tea.Println(noticeLine),
				waitForEvent(m.events),
			)
		}

		// Done：Loop 完成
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
			m.finishTurn()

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

// handleToolEvent 处理工具开始/结束事件，支持并发批多个工具行。
func (m *Model) handleToolEvent(t *agent.ToolEvent) (tea.Model, tea.Cmd) {
	if t.Phase == agent.PhaseStart {
		// 首个工具前，若已有 preamble 文本，先提交到 scrollback
		if len(m.curTools) == 0 && m.curReply.Len() > 0 {
			preamble := m.curReply.String()
			m.curReply.Reset()
			return m, tea.Sequence(
				tea.Println(preamble),
				waitForEvent(m.events),
			)
		}
		// 追加到执行中工具列表
		m.curTools = append(m.curTools, toolDisplay{name: t.Name, args: t.Args})
		return m, waitForEvent(m.events)
	}

	// PhaseEnd：从 curTools 中移除队首（由于 Start/End 都按调用序，弹首即对应）
	if len(m.curTools) > 0 {
		m.curTools = m.curTools[1:]
	}

	toolLine := toolLine(t.Name, t.Args)
	resultSummary := toolResultSummary(t.Result, t.IsError)

	return m, tea.Sequence(
		tea.Println(toolLine),
		tea.Println(resultSummary),
		waitForEvent(m.events),
	)
}

// finishTurn 清理本轮状态，回到 idle（保留跨轮保持的字段）。
func (m *Model) finishTurn() {
	m.curReply.Reset()
	m.curTools = nil
	m.events = nil
	m.iter = 0
	if m.turnCancel != nil {
		m.turnCancel()
		m.turnCancel = nil
	}
	m.state = stateIdle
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
	var statusLines []string
	if len(m.curTools) > 0 {
		// 多个并发工具：逐行渲染 ● name(args) Running…
		for _, ct := range m.curTools {
			toolLabel := fmt.Sprintf("%s %s(%s) 执行中…", spinnerView, ct.name, ct.args)
			statusLines = append(statusLines, toolLabel)
		}
	} else {
		iterSuffix := ""
		if m.iter > 0 {
			iterSuffix = fmt.Sprintf(" · 第 %d 轮", m.iter)
		}
		statusLines = append(statusLines,
			fmt.Sprintf("%s 正在思考… (%s%s)", spinnerView, elapsed.Round(time.Second), iterSuffix))
	}

	// 当前回复（纯文本逐字）
	reply := m.curReply.String()

	// 等待中的输入区占位（青色边框，清晰可见）
	inputArea := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(lipgloss.Color("6")).
		Width(m.width - 4).
		Render("⏳ 等待回复中...")

	// 状态栏（含模式 + 用量）
	statusBar := renderStatusBar(m.provider, m.mode, m.usageIn, m.usageOut, m.width)

	return lipgloss.JoinVertical(
		lipgloss.Top,
		strings.Join(statusLines, "\n"),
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
		req := llm.Request{
			Messages: conv.Messages(),
			System:   llm.System{},
		}
		stream := prov.Stream(ctx, req)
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

// renderStatusBar 渲染底部状态栏：左 provider 名（+ 模式标记），右 model 名 + 累计用量。
func renderStatusBar(p llm.Provider, mode agent.Mode, usageIn, usageOut int64, width int) string {
	if p == nil {
		return ""
	}

	// 左侧：provider 名 + 模式标记
	left := p.Name()
	if mode == agent.ModePlan {
		planBadge := lipgloss.NewStyle().
			Background(lipgloss.Color("3")). // 黄色背景
			Foreground(lipgloss.Color("0")). // 黑色文字
			Render(" PLAN ")
		left = left + " " + planBadge
	}

	// 右侧：model 名 + token 用量
	right := p.Model()
	if usageIn > 0 || usageOut > 0 {
		right = right + fmt.Sprintf(" ↑%s ↓%s tok", compactNum(usageIn), compactNum(usageOut))
	}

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

// compactNum 将数字转为紧凑格式（如 1.2k）。
func compactNum(n int64) string {
	if n < 1000 {
		return fmt.Sprintf("%d", n)
	}
	if n < 1000000 {
		return fmt.Sprintf("%.1fk", float64(n)/1000)
	}
	return fmt.Sprintf("%.1fM", float64(n)/1000000)
}

// viewIdle 渲染空闲状态的动态区域。
func (m *Model) viewIdle() string {
	inputArea := lipgloss.NewStyle().
		Width(m.width - 4).
		Border(lipgloss.RoundedBorder()).
		BorderForeground(lipgloss.Color("6")).
		Render(m.textarea.View())
	statusBar := renderStatusBar(m.provider, m.mode, m.usageIn, m.usageOut, m.width)
	return lipgloss.JoinVertical(lipgloss.Top, "", inputArea, statusBar)
}
