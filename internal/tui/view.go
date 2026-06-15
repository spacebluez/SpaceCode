// Package tui 提供终端界面的 View 拼装、样式定义和渲染辅助。
package tui

import (
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

// lipglossSelected 用于 provider 选择列表中高亮当前项。
var lipglossSelected = lipgloss.NewStyle().
	Bold(true)

// initListMsg 用于在 Init 阶段异步构造 provider 选择列表。
type initListMsg struct{}

// initListCmd 返回一个构造 initListMsg 的命令。
func initListCmd() tea.Cmd {
	return func() tea.Msg {
		return initListMsg{}
	}
}
