package tui

import (
	"fmt"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/bubbles/v2/spinner"
	"charm.land/lipgloss/v2"

	"spacecode/internal/llm"
)

// streamMsg 将 llm.StreamEvent 包装为 bubbletea 消息。
type streamMsg llm.StreamEvent

// waitForEvent 返回一个 Cmd，从 channel 中读取一个事件并包装为 streamMsg。
// channel 关闭时，返回一个 Done=true 的空事件。
func waitForEvent(ch <-chan llm.StreamEvent) tea.Cmd {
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
		if msg.Err != nil {
			// 错误：提交错误块到 scrollback，回空闲
			errBlock := "✗ 错误: " + msg.Err.Error()
			m.state = stateIdle
			if m.cancel != nil {
				m.cancel()
			}
			return m, tea.Sequence(
				tea.Println(errBlock),
				tea.Println(""),
			)
		}

		if msg.Done {
			// 本轮正常结束：glamour 渲染 → scrollback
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
			m.state = stateIdle

			return m, tea.Sequence(
				tea.Println(fullBlock),
				tea.Println(""),
			)
		}

		if msg.Text != "" {
			m.curReply.WriteString(msg.Text)
			return m, waitForEvent(m.events)
		}

		return m, waitForEvent(m.events)
	}

	return m, nil
}

// viewStreaming 渲染流式状态的动态区域。
func (m *Model) viewStreaming() string {
	elapsed := time.Since(m.turnStart)
	spinnerView := m.spinner.View()

	// 进行中指示行
	statusLabel := fmt.Sprintf("%s 正在思考… (%s)", spinnerView, elapsed.Round(time.Second))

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

// renderStatusBar 渲染底部状态栏：左 provider 名，右 model 名。
// 使用暗色背景 + 亮色文字，Windows/Linux 通用。
func renderStatusBar(p llm.Provider, width int) string {
	if p == nil {
		return ""
	}
	left := p.Name()
	right := p.Model()

	// 状态栏样式：暗底亮字，跨平台清晰可见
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
		BorderForeground(lipgloss.Color("6")). // 青色边框，确保在深色终端可见
		Render(m.textarea.View())
	statusBar := renderStatusBar(m.provider, m.width)
	return lipgloss.JoinVertical(lipgloss.Top, "", inputArea, statusBar)
}
