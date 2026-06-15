package tui

import (
	"fmt"
	"io"

	tea "charm.land/bubbletea/v2"
	"charm.land/bubbles/v2/list"

	"spacecode/internal/config"
	"spacecode/internal/llm"
)

// providerItem 是 list.Item 的实现，表示一个可选 provider。
type providerItem struct {
	name  string
	model string
	cfg   config.ProviderConfig
}

func (i providerItem) FilterValue() string { return i.name + " " + i.model }

// providerDelegate 是 list.ItemDelegate 的实现，渲染 provider 条目。
type providerDelegate struct{}

func (d providerDelegate) Height() int                                   { return 1 }
func (d providerDelegate) Spacing() int                                  { return 0 }
func (d providerDelegate) Update(_ tea.Msg, _ *list.Model) tea.Cmd       { return nil }
func (d providerDelegate) Render(w io.Writer, m list.Model, index int, item list.Item) {
	p := item.(providerItem)
	display := fmt.Sprintf("%s  (%s)", p.name, p.model)
	if index == m.Index() {
		fmt.Fprint(w, "❯ "+lipglossSelected.Render(display))
	} else {
		fmt.Fprint(w, "  "+display)
	}
}

// updateSelecting 处理选择状态的 Update。
func (m *Model) updateSelecting(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		switch msg.String() {
		case "enter":
			// 用户选定一个 provider
			if len(m.list.Items()) == 0 {
				return m, nil
			}
			item, ok := m.list.SelectedItem().(providerItem)
			if !ok {
				return m, nil
			}
			p, err := llm.New(item.cfg)
			if err != nil {
				return m, tea.Sequence(
					tea.Println("Provider 初始化失败："+err.Error()),
					tea.Quit,
				)
			}
			m.provider = p
			m.state = stateIdle

			// 打印 banner 到 scrollback
			return m, tea.Println("") // banner 已在 Init 打印，这里确保滚动
		case "q", "ctrl+c":
			return m, tea.Sequence(tea.Println(""), tea.Quit)
		}
	}

	var cmd tea.Cmd
	m.list, cmd = m.list.Update(msg)
	return m, cmd
}

// viewSelecting 渲染选择界面。
func (m *Model) viewSelecting() string {
	if len(m.list.Items()) == 0 {
		return "初始化 provider 列表..."
	}
	return "请选择一个 provider（方向键 ↑↓ 移动，Enter 确认）：\n\n" + m.list.View()
}
