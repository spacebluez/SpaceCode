// Package tui 是 bubbletea 应用程序，承载选择/对话/流式/待批准的交互与渲染。
package tui

import (
	"context"
	"strings"
	"time"

	"charm.land/bubbles/v2/list"
	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"
	"charm.land/glamour/v2"
	"charm.land/lipgloss/v2"

	"spacecode/internal/agent"
	"spacecode/internal/config"
	"spacecode/internal/conversation"
	"spacecode/internal/llm"
	"spacecode/internal/permission"
	"spacecode/internal/prompt"
	"spacecode/internal/tool"
)

// sessionState 表示当前 TUI 状态。
type sessionState int

const (
	stateSelecting sessionState = iota // 多 provider 时的选择界面
	stateIdle                          // 等待用户输入
	stateStreaming                     // 等待/接收模型流（spinner+计时）
	stateApproving                     // 人在回路待批准（三选一菜单）
)

// toolDisplay 表示当前执行中的工具信息，非空时渲染执行指示。
type toolDisplay struct {
	name string
	args string
}

// Model 是 bubbletea 应用的顶层模型。
type Model struct {
	state    sessionState
	textarea textarea.Model
	spinner  spinner.Model
	list     list.Model // 仅多 provider 时使用
	renderer *glamour.TermRenderer

	providers []config.ProviderConfig
	provider  llm.Provider
	registry  *tool.Registry
	engine    *permission.Engine // 权限引擎（五层防御）
	conv      *conversation.Conversation

	events     <-chan agent.Event // 当前 agent 事件 channel
	curReply   strings.Builder    // 本轮 assistant 增量缓冲
	curTools   []toolDisplay      // 当前执行中的工具列表（支持并发批多行）
	turnStart  time.Time          // 计时起点
	width      int
	height     int
	ctx        context.Context
	cancel     context.CancelFunc // 程序级取消（退出）
	turnCancel context.CancelFunc // 本轮取消（不退出，回空闲）

	// ch04 新增：Agent Loop 状态
	mode     permission.Mode // 当前权限模式，跨轮保持
	iter     int             // 当前迭代轮次
	usageIn  int64           // 会话累计输入 token
	usageOut int64           // 会话累计输出 token

	// ch06 新增：人在回路状态
	pending       *agent.ApprovalRequest // 当前待批准请求（非空=正在等用户决策）
	approveCursor int                    // 待批准菜单光标（0/1/2）

	// 版本信息
	version string
	cwd     string
}

// New 创建一个新的 TUI Model。engine 提供权限引擎；registry 提供工具注册中心。
func New(providers []config.ProviderConfig, version, cwd string, registry *tool.Registry, engine *permission.Engine) *Model {
	// textarea 初始化：显式深色主题样式，确保在深色终端上清晰可见
	ta := textarea.New()
	ta.Prompt = "❯ "
	ta.Placeholder = "输入消息..."
	ta.ShowLineNumbers = false
	ta.SetHeight(1) // 单行输入，和 Claude Code 一致

	// 设置 textarea 样式：确保文字、游标、边框在深色背景上都可见
	taStyles := textarea.DefaultDarkStyles()
	// 聚焦态样式
	taStyles.Focused.Prompt = lipgloss.NewStyle().Foreground(lipgloss.Color("6"))      // 青色 ❯ 提示符
	taStyles.Focused.Text = lipgloss.NewStyle().Foreground(lipgloss.Color("15"))       // 亮白文字
	taStyles.Focused.Placeholder = lipgloss.NewStyle().Foreground(lipgloss.Color("8")) // 灰色占位符
	taStyles.Focused.CursorLine = lipgloss.NewStyle().Foreground(lipgloss.Color("6"))  // 青色光标行
	// 非聚焦态复用相同样式（避免失焦后看不见）
	taStyles.Blurred = taStyles.Focused
	// 游标样式：青色块状游标（Windows/Linux 通用），不闪烁
	taStyles.Cursor = textarea.CursorStyle{
		Color: lipgloss.Color("6"),
		Shape: tea.CursorBlock, // 块状游标，兼容性最好
		Blink: false,           // Windows 终端闪烁支持不一
	}
	ta.SetStyles(taStyles)

	// spinner
	sp := spinner.New()

	// glamour renderer
	r, _ := glamour.NewTermRenderer(
		glamour.WithWordWrap(80),
	)

	m := Model{
		state:     stateIdle,
		textarea:  ta,
		spinner:   sp,
		renderer:  r,
		providers: providers,
		registry:  registry,
		engine:    engine,
		conv:      &conversation.Conversation{},
		mode:      engine.StartMode(),
		version:   version,
		cwd:       cwd,
	}

	// 决定初始状态
	if len(providers) > 1 {
		m.state = stateSelecting
		// 构造选择列表
		items := make([]list.Item, len(providers))
		for i, p := range providers {
			items[i] = providerItem{name: p.Name, model: p.Model, cfg: p}
		}
		l := list.New(items, providerDelegate{}, 80, 20)
		l.Title = "选择 Provider"
		m.list = l
	} else if len(providers) == 1 {
		p, err := llm.New(providers[0])
		if err != nil {
			// 配置错误——Init 中通过 Println 报错并退出
			m.provider = nil
		} else {
			m.provider = p
		}
	}

	return &m
}

// Init 返回初始命令。
func (m *Model) Init() tea.Cmd {
	var cmds []tea.Cmd

	// 若 provider 构造失败，打印错误并退出
	if len(m.providers) == 1 && m.provider == nil {
		return tea.Sequence(
			tea.Println("配置错误：无法初始化 provider，请检查 .spacecode/config.yaml"),
			tea.Quit,
		)
	}

	// 单 provider 直接进对话：打印 banner 到 scrollback
	if m.state == stateIdle && m.provider != nil {
		cmds = append(cmds, tea.Println(prompt.RenderBanner(m.version, m.cwd)))
	}

	// 空闲状态：聚焦 textarea
	if m.state == stateIdle {
		cmds = append(cmds, m.textarea.Focus())
	}
	// 选择状态也需要初始化 list（在 select.go 中）
	return tea.Batch(cmds...)
}

// Update 处理消息并更新模型。
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	// 全局快捷键
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.textarea.SetWidth(msg.Width - 4) // 留边框空间
		// 重建 renderer 以适应新宽度
		r, _ := glamour.NewTermRenderer(
			glamour.WithWordWrap(msg.Width - 8),
		)
		m.renderer = r

	case tea.KeyPressMsg:
		switch msg.String() {
		case "ctrl+c":
			if m.state == stateStreaming || m.state == stateApproving {
				// ch06: approving 态取消 → 先解 agent 阻塞再取消本轮
				if m.state == stateApproving && m.pending != nil {
					// 缓冲=1，不阻塞
					select {
					case m.pending.Respond <- permission.OutcomeDenyOnce:
					default:
					}
				}
				// 取消本轮，回空闲态，不退出程序
				if m.turnCancel != nil {
					m.turnCancel()
				}
				return m, waitForEvent(m.events) // 等 agent 收尾后关闭 channel
			}
			// 空闲态：退出程序
			if m.cancel != nil {
				m.cancel()
			}
			return m, tea.Sequence(tea.Println(""), tea.Quit)
		case "esc":
			if m.state == stateStreaming || m.state == stateApproving {
				if m.state == stateApproving && m.pending != nil {
					select {
					case m.pending.Respond <- permission.OutcomeDenyOnce:
					default:
					}
				}
				if m.turnCancel != nil {
					m.turnCancel()
				}
				return m, waitForEvent(m.events)
			}
		case "shift+tab":
			// 仅在空闲态循环切换权限模式（F7）
			if m.state == stateIdle {
				m.mode = nextMode(m.mode)
				return m, tea.Println(noticeBlock("已切换到 " + modeLabel(m.mode) + " 模式"))
			}
		}
	}

	// 按状态分发
	switch m.state {
	case stateSelecting:
		return m.updateSelecting(msg)
	case stateIdle:
		return m.updateIdle(msg)
	case stateStreaming:
		return m.updateStreaming(msg)
	case stateApproving:
		return m.updateApproving(msg)
	}

	return m, nil
}

// View 返回要渲染的动态区域内容。
func (m *Model) View() tea.View {
	var content string

	switch m.state {
	case stateSelecting:
		content = m.viewSelecting()
	case stateIdle:
		content = m.viewIdle()
	case stateStreaming:
		content = m.viewStreaming()
	case stateApproving:
		content = m.viewApproving()
	}

	v := tea.NewView(content)
	// 不使用 altscreen —— 采用 scrollback 模型
	v.AltScreen = false
	return v
}

// Run 启动 TUI 程序。
func (m *Model) Run() error {
	p := tea.NewProgram(m)
	_, err := p.Run()
	return err
}

// updateIdle 处理空闲状态的 Update。
func (m *Model) updateIdle(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		switch msg.String() {
		case "enter":
			return m.handleSubmit()
		}
	}

	// 默认：交给 textarea 处理
	var cmd tea.Cmd
	m.textarea, cmd = m.textarea.Update(msg)
	return m, cmd
}

// handleSubmit 处理用户提交的消息。
func (m *Model) handleSubmit() (tea.Model, tea.Cmd) {
	text := strings.TrimSpace(m.textarea.Value())
	if text == "" {
		return m, nil
	}

	// 处理 /exit 命令
	if text == "/exit" {
		if m.cancel != nil {
			m.cancel()
		}
		return m, tea.Sequence(tea.Println(""), tea.Quit)
	}

	// 处理 /plan 命令：进入计划模式
	if text == "/plan" {
		m.mode = permission.ModePlan
		m.textarea.Reset()
		return m, tea.Println("── 已进入计划模式（仅只读工具）──")
	}

	// 处理 /do 命令：切回 default 模式并立即按计划执行
	if text == "/do" {
		m.mode = permission.ModeDefault
		m.conv.AddUser(prompt.ExecuteDirective)
		m.textarea.Reset()
		// 走与普通提交相同的流程
		return m, m.startTurn(prompt.ExecuteDirective)
	}

	// 追加用户消息
	m.conv.AddUser(text)

	// 提交用户输入块到 scrollback
	userBlock := "▸ " + text

	return m, m.startTurn(userBlock)
}

// startTurn 启动一轮 Agent Loop（共用逻辑：/do 和普通文本）。
func (m *Model) startTurn(userBlock string) tea.Cmd {
	// 创建本轮 ctx（派生自程序级 ctx）
	m.ctx, m.cancel = context.WithCancel(context.Background())
	turnCtx, turnCancel := context.WithCancel(m.ctx)
	m.turnCancel = turnCancel

	if m.registry != nil {
		m.events = agent.New(m.provider, m.registry, m.version, m.engine).Run(turnCtx, m.conv, m.mode)
	} else {
		// 无工具注册中心时，降级为纯文本流（兼容旧行为）
		m.events = agentLegacyStream(turnCtx, m.provider, m.conv)
	}
	m.turnStart = time.Now()
	m.curReply.Reset()
	m.curTools = nil
	m.iter = 0

	// 清空输入框
	m.textarea.Reset()
	m.state = stateStreaming

	return tea.Batch(
		tea.Println(userBlock),
		waitForEvent(m.events),
		m.spinner.Tick,
	)
}

// nextMode 循环切换四档权限模式：default → acceptEdits → plan → bypassPermissions → default。
func nextMode(m permission.Mode) permission.Mode {
	return permission.Mode((int(m) + 1) % 4)
}

// modeLabel 返回模式中文展示标签。
func modeLabel(m permission.Mode) string {
	switch m {
	case permission.ModeDefault:
		return "DEFAULT"
	case permission.ModeAcceptEdits:
		return "ACCEPT EDITS"
	case permission.ModePlan:
		return "PLAN"
	case permission.ModeBypass:
		return "BYPASS"
	default:
		return "DEFAULT"
	}
}

// noticeBlock 构造提示信息块。
func noticeBlock(text string) string {
	return lipgloss.NewStyle().
		Foreground(lipgloss.Color("8")).
		Render("  " + text)
}
