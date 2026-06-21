package agent

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"spacecode/internal/conversation"
	"spacecode/internal/llm"
	"spacecode/internal/permission"
	"spacecode/internal/tool"
)

// newTestEngine 构造一个基于临时目录的权限引擎，用于测试。
// 引擎构造失败时直接 skip（不影响正常测试流程）。
func newTestEngine(t *testing.T) *permission.Engine {
	t.Helper()
	eng, _ := permission.NewEngine(t.TempDir())
	return eng
}

// fakeProvider 实现 llm.Provider，按预置脚本返回流事件，支持多轮。
type fakeProvider struct {
	name   string
	model  string
	script [][]llm.StreamEvent // 第 N 次 Stream 调用返回第 N 条脚本
	calls  int                 // 已调用次数

	// 记录最近一次 Stream 收到的 Request，供断言
	lastReq llm.Request
}

func (p *fakeProvider) Name() string  { return p.name }
func (p *fakeProvider) Model() string { return p.model }

func (p *fakeProvider) Stream(ctx context.Context, req llm.Request) <-chan llm.StreamEvent {
	p.lastReq = req

	ch := make(chan llm.StreamEvent)
	go func() {
		defer close(ch)

		idx := p.calls
		p.calls++

		if idx >= len(p.script) {
			ch <- llm.StreamEvent{Done: true}
			return
		}

		for _, evt := range p.script[idx] {
			select {
			case <-ctx.Done():
				return
			default:
			}
			ch <- evt
		}
	}()
	return ch
}

// makeScript 快捷构造一轮脚本：按序发出 text/toolcalls/usage/done。
func makeScript(texts []string, toolCalls []llm.ToolCall, usage *llm.Usage) []llm.StreamEvent {
	var s []llm.StreamEvent
	for _, t := range texts {
		s = append(s, llm.StreamEvent{Text: t})
	}
	if len(toolCalls) > 0 {
		s = append(s, llm.StreamEvent{ToolCalls: toolCalls})
	}
	if usage != nil {
		s = append(s, llm.StreamEvent{Usage: usage})
	}
	s = append(s, llm.StreamEvent{Done: true})
	return s
}

// ─── 插桩工具（用于场景 D、E）───

// roTool 只读插桩工具
type roTool struct {
	executed   *atomic.Int32
	concurrent *atomic.Int32 // 记录同时在跑的 goroutine 数峰值
}

func (t *roTool) Name() string        { return "ro_tool" }
func (t *roTool) Description() string { return "只读插桩" }
func (t *roTool) ReadOnly() bool      { return true }
func (t *roTool) Parameters() map[string]any {
	return map[string]any{
		"type":       "object",
		"properties": map[string]any{},
	}
}
func (t *roTool) Execute(ctx context.Context, args json.RawMessage) tool.Result {
	// 记录目前在跑的并发数
	_ = t.concurrent.Add(1)
	defer t.concurrent.Add(-1)
	t.executed.Add(1)
	// 短暂 sleep 让并发测试有机会观测到重叠
	time.Sleep(50 * time.Millisecond)
	return tool.Result{Content: "ro_done"}
}

// rwTool 有副作用插桩工具
type rwTool struct {
	started *atomic.Int32 // 记录执行时 ro 并发数
}

func (t *rwTool) Name() string        { return "rw_tool" }
func (t *rwTool) Description() string { return "读写插桩" }
func (t *rwTool) ReadOnly() bool      { return false }
func (t *rwTool) Parameters() map[string]any {
	return map[string]any{
		"type":       "object",
		"properties": map[string]any{},
	}
}
func (t *rwTool) Execute(ctx context.Context, args json.RawMessage) tool.Result {
	t.started.Add(1)
	return tool.Result{Content: "rw_done"}
}

// blockingTool 阻塞直到 ctx 取消，用于场景 E
type blockingTool struct{}

func (t *blockingTool) Name() string        { return "block_tool" }
func (t *blockingTool) Description() string { return "阻塞插桩" }
func (t *blockingTool) ReadOnly() bool      { return true } // 测试桩：归只读避免权限 Ask
func (t *blockingTool) Parameters() map[string]any {
	return map[string]any{
		"type":       "object",
		"properties": map[string]any{},
	}
}
func (t *blockingTool) Execute(ctx context.Context, args json.RawMessage) tool.Result {
	<-ctx.Done()
	return tool.Result{Content: noticeCancelled, IsError: true}
}

// ─── 场景 A：多轮链路（AC1/AC2）───

func TestAgent_MultiTurnRealWork(t *testing.T) {
	reg := tool.NewRegistry()
	reg.Register(&echoTool{})

	prov := &fakeProvider{name: "test", model: "test", script: [][]llm.StreamEvent{
		// 第 1 轮：模型请求 read_file
		makeScript([]string{"Let me read the file..."}, []llm.ToolCall{{
			ID: "call_1", Name: "echo", Input: json.RawMessage(`{"message":"hello"}`),
		}}, nil),
		// 第 2 轮：拿到结果，给出最终答复
		makeScript([]string{"Done: got ", "hello"}, nil, &llm.Usage{InputTokens: 100, OutputTokens: 50}),
	}}

	agent := New(prov, reg, "test", newTestEngine(t))
	conv := &conversation.Conversation{}
	conv.AddUser("read and answer")

	ctx := context.Background()
	evCh := agent.Run(ctx, conv, permission.ModeDefault)
	var got []Event
	for evt := range evCh {
		got = append(got, evt)
	}

	// 验证事件类型覆盖
	hasIter1 := false
	hasToolStart := false
	hasToolEnd := false
	hasUsage := false
	hasIter2 := false
	hasFinalText := false
	hasDone := false

	for _, evt := range got {
		switch {
		case evt.Iter == 1:
			hasIter1 = true
		case evt.Iter == 2:
			hasIter2 = true
		case evt.Tool != nil && evt.Tool.Phase == PhaseStart:
			hasToolStart = true
		case evt.Tool != nil && evt.Tool.Phase == PhaseEnd:
			hasToolEnd = true
		case evt.Usage != nil:
			hasUsage = true
			if evt.Usage.Input != 100 || evt.Usage.Output != 50 {
				t.Errorf("Usage 不匹配: got %+v", evt.Usage)
			}
		case evt.Done:
			hasDone = true
		case evt.Text != "":
			// 第二轮有文本
			hasFinalText = true
		}
	}

	if !hasIter1 {
		t.Error("应有 Iter=1 事件")
	}
	if !hasIter2 {
		t.Error("应有 Iter=2 事件")
	}
	if !hasToolStart {
		t.Error("应有工具开始事件")
	}
	if !hasToolEnd {
		t.Error("应有工具结束事件")
	}
	if !hasUsage {
		t.Error("应有 Usage 事件")
	}
	if !hasFinalText {
		t.Error("应有最终文本答复")
	}
	if !hasDone {
		t.Error("应有 Done 事件")
	}

	// 验证 conv 历史：末尾为 assistant 文本
	if conv.LastRole() != llm.RoleAssistant {
		t.Errorf("最后一条消息角色应为 assistant，实际 %s", conv.LastRole())
	}

	// 验证 conv 中间有 tool_use 回合和 RoleTool 回合
	msgs := conv.Messages()
	hasAssistantWithCalls := false
	hasToolResults := false
	for _, m := range msgs {
		if m.Role == llm.RoleAssistant && len(m.ToolCalls) > 0 {
			hasAssistantWithCalls = true
		}
		if m.Role == llm.RoleTool {
			hasToolResults = true
		}
	}
	if !hasAssistantWithCalls {
		t.Error("conv 应包含 assistant+toolcalls 回合")
	}
	if !hasToolResults {
		t.Error("conv 应包含 tool 结果回合")
	}
}

// ─── 场景 B：迭代上限（AC3）───

func TestAgent_MaxIterations(t *testing.T) {
	reg := tool.NewRegistry()
	reg.Register(&echoTool{})

	// 每次都返回同一个工具调用（恒不打住）
	iterScript := makeScript(nil, []llm.ToolCall{{
		ID: "call_1", Name: "echo", Input: json.RawMessage(`{"message":"x"}`),
	}}, nil)

	script := make([][]llm.StreamEvent, maxIterations)
	for i := range script {
		script[i] = iterScript
	}

	prov := &fakeProvider{name: "test", model: "test", script: script}
	agent := New(prov, reg, "test", newTestEngine(t))
	conv := &conversation.Conversation{}
	conv.AddUser("keep going")

	ctx := context.Background()
	evCh := agent.Run(ctx, conv, permission.ModeDefault)
	var got []Event
	for evt := range evCh {
		got = append(got, evt)
	}

	// 断言恰好 maxIterations 次请求后停
	if prov.calls != maxIterations {
		t.Errorf("应恰好调用 %d 次 Stream，实际 %d", maxIterations, prov.calls)
	}

	// 断言收到 Notice(noticeMaxIter)
	hasNotice := false
	for _, evt := range got {
		if evt.Notice == noticeMaxIter {
			hasNotice = true
		}
	}
	if !hasNotice {
		t.Errorf("应收到 Notice(%q)，未收到", noticeMaxIter)
	}

	// conv 末尾为 assistant
	if conv.LastRole() != llm.RoleAssistant {
		t.Errorf("最后一条消息角色应为 assistant，实际 %s", conv.LastRole())
	}
}

// ─── 场景 C：连续未知工具（AC4）───

func TestAgent_UnknownTools(t *testing.T) {
	reg := tool.NewRegistry()
	reg.Register(&echoTool{})

	// 连续返回未注册工具调用
	unknownCall := []llm.ToolCall{{
		ID: "u1", Name: "nonexistent_tool", Input: json.RawMessage(`{}`),
	}}

	script := make([][]llm.StreamEvent, maxUnknownRun)
	for i := range script {
		script[i] = makeScript([]string{"trying..."}, unknownCall, nil)
	}

	prov := &fakeProvider{name: "test", model: "test", script: script}
	agent := New(prov, reg, "test", newTestEngine(t))
	conv := &conversation.Conversation{}
	conv.AddUser("test")

	ctx := context.Background()
	evCh := agent.Run(ctx, conv, permission.ModeDefault)
	var got []Event
	for evt := range evCh {
		got = append(got, evt)
	}

	if prov.calls != maxUnknownRun {
		t.Errorf("应恰好调用 %d 次 Stream，实际 %d", maxUnknownRun, prov.calls)
	}

	hasNotice := false
	for _, evt := range got {
		if evt.Notice == noticeUnknownTools {
			hasNotice = true
		}
	}
	if !hasNotice {
		t.Errorf("应收到 Notice(%q)，未收到", noticeUnknownTools)
	}
}

func TestAgent_UnknownToolsReset(t *testing.T) {
	reg := tool.NewRegistry()
	reg.Register(&echoTool{})

	unknownCall := []llm.ToolCall{{
		ID: "u1", Name: "nonexistent_tool", Input: json.RawMessage(`{}`),
	}}
	knownCall := []llm.ToolCall{{
		ID: "k1", Name: "echo", Input: json.RawMessage(`{"message":"hi"}`),
	}}

	// 第 1 轮：未知工具；第 2 轮：已知工具 → 计数应重置；第 3 轮：纯文本（自然完成）
	script := [][]llm.StreamEvent{
		makeScript(nil, unknownCall, nil),
		makeScript(nil, knownCall, nil),
		makeScript([]string{"done"}, nil, nil),
	}

	prov := &fakeProvider{name: "test", model: "test", script: script}
	agent := New(prov, reg, "test", newTestEngine(t))
	conv := &conversation.Conversation{}
	conv.AddUser("test")

	ctx := context.Background()
	evCh := agent.Run(ctx, conv, permission.ModeDefault)
	var got []Event
	for evt := range evCh {
		got = append(got, evt)
	}

	// 不应提前停止（应走完 3 轮自然完成）
	if prov.calls != 3 {
		t.Errorf("应正常走完 3 轮，实际 %d 轮", prov.calls)
	}

	// 最终 Done
	hasDone := false
	for _, evt := range got {
		if evt.Done {
			hasDone = true
		}
	}
	if !hasDone {
		t.Error("应正常 Done 完成")
	}
}

// ─── 场景 D：保序分批并发（AC8）───

func TestAgent_BatchedConcurrency(t *testing.T) {
	reg := tool.NewRegistry()
	ro1 := &roTool{executed: &atomic.Int32{}, concurrent: &atomic.Int32{}}
	ro2 := &otherROTool{executed: &atomic.Int32{}, concurrent: &atomic.Int32{}}
	rw := &rwTool{started: &atomic.Int32{}}
	reg.Register(ro1)
	reg.Register(ro2)
	reg.Register(rw)

	calls := []llm.ToolCall{
		{ID: "c1", Name: "ro_tool", Input: json.RawMessage(`{}`)},
		{ID: "c2", Name: "other_ro_tool", Input: json.RawMessage(`{}`)},
		{ID: "c3", Name: "rw_tool", Input: json.RawMessage(`{}`)},
	}

	script := [][]llm.StreamEvent{
		makeScript(nil, calls, nil),
		makeScript([]string{"all done"}, nil, nil),
	}

	prov := &fakeProvider{name: "test", model: "test", script: script}
	agent := New(prov, reg, "test", newTestEngine(t))
	conv := &conversation.Conversation{}
	conv.AddUser("test")

	ctx := context.Background()
	evCh := agent.Run(ctx, conv, permission.ModeBypass)
	var got []Event
	for evt := range evCh {
		got = append(got, evt)
	}

	// ro1 + ro2 都应该执行了
	if ro1.executed.Load() != 1 {
		t.Errorf("ro1 应执行 1 次，实际 %d", ro1.executed.Load())
	}
	if ro2.executed.Load() != 1 {
		t.Errorf("ro2 应执行 1 次，实际 %d", ro2.executed.Load())
	}
	// rw 应该执行了
	if rw.started.Load() != 1 {
		t.Errorf("rw 应执行 1 次，实际 %d", rw.started.Load())
	}

	// 验证 conv 中的工具结果顺序与调用序一致
	msgs := conv.Messages()
	var resultIDs []string
	for _, m := range msgs {
		for _, tr := range m.ToolResults {
			resultIDs = append(resultIDs, tr.ToolCallID)
		}
	}
	expected := []string{"c1", "c2", "c3"}
	if len(resultIDs) != 3 {
		t.Fatalf("应有 3 个工具结果，实际 %d: %v", len(resultIDs), resultIDs)
	}
	for i := range expected {
		if resultIDs[i] != expected[i] {
			t.Errorf("工具结果[%d] 应为 %s，实际 %s", i, expected[i], resultIDs[i])
		}
	}

	// 验证事件顺序：ToolStart 按 c1, c2, c3；ToolEnd 也按 c1, c2, c3
	var startNames []string
	var endNames []string
	for _, evt := range got {
		if evt.Tool != nil && evt.Tool.Phase == PhaseStart {
			startNames = append(startNames, evt.Tool.Name)
		}
		if evt.Tool != nil && evt.Tool.Phase == PhaseEnd {
			endNames = append(endNames, evt.Tool.Name)
		}
	}
	expectedStart := []string{"ro_tool", "other_ro_tool", "rw_tool"}
	expectedEnd := []string{"ro_tool", "other_ro_tool", "rw_tool"}
	if len(startNames) != 3 {
		t.Fatalf("应有 3 个 Start 事件，实际 %d: %v", len(startNames), startNames)
	}
	if len(endNames) != 3 {
		t.Fatalf("应有 3 个 End 事件，实际 %d: %v", len(endNames), endNames)
	}
	for i := range expectedStart {
		if startNames[i] != expectedStart[i] {
			t.Errorf("Start[%d] 应为 %s，实际 %s", i, expectedStart[i], startNames[i])
		}
		if endNames[i] != expectedEnd[i] {
			t.Errorf("End[%d] 应为 %s，实际 %s", i, expectedEnd[i], endNames[i])
		}
	}
}

// ─── 场景 E：取消历史一致（AC9）───

func TestAgent_CancelHistoryConsistency(t *testing.T) {
	reg := tool.NewRegistry()
	reg.Register(&blockingTool{})

	calls := []llm.ToolCall{{
		ID: "b1", Name: "block_tool", Input: json.RawMessage(`{}`),
	}}

	script := [][]llm.StreamEvent{
		makeScript(nil, calls, nil),
	}

	prov := &fakeProvider{name: "test", model: "test", script: script}
	agent := New(prov, reg, "test", newTestEngine(t))
	conv := &conversation.Conversation{}
	conv.AddUser("test")

	turnCtx, cancel := context.WithCancel(context.Background())
	defer cancel()

	evCh := agent.Run(turnCtx, conv, permission.ModeDefault)

	// 等待到工具 Start 发出后再取消
	var got []Event
	cancelled := false
	for evt := range evCh {
		got = append(got, evt)
		if evt.Tool != nil && evt.Tool.Phase == PhaseStart && !cancelled {
			cancelled = true
			// 给一点时间让 tool 进入 Execute（阻塞态）
			time.Sleep(10 * time.Millisecond)
			cancel()
		}
	}

	// 验证 conv 末尾是 assistant 文本
	if conv.LastRole() != llm.RoleAssistant {
		t.Errorf("取消后最后一条消息角色应为 assistant，实际 %s", conv.LastRole())
	}

	// 验证 conv 中有 tool_results（"已取消"占位）
	msgs := conv.Messages()
	hasToolResults := false
	for _, m := range msgs {
		if m.Role == llm.RoleTool {
			hasToolResults = true
		}
	}
	if !hasToolResults {
		t.Error("取消后 conv 应包含 tool_results 回合")
	}

	// 验证后续可以正常对话（角色交替未坏）
	script2 := [][]llm.StreamEvent{
		makeScript([]string{"recovered"}, nil, nil),
	}
	prov2 := &fakeProvider{name: "test2", model: "test2", script: script2}
	agent2 := New(prov2, reg, "test", newTestEngine(t))
	// IMPORTANT: change the agent but reuse the same conv to test history consistency

	ctx2 := context.Background()
	evCh2 := agent2.Run(ctx2, conv, permission.ModeDefault)
	var got2 []Event
	for evt := range evCh2 {
		got2 = append(got2, evt)
	}

	hasDone := false
	for _, evt := range got2 {
		if evt.Done {
			hasDone = true
		}
	}
	if !hasDone {
		t.Error("取消后再对话应正常完成")
	}

	// Verify that agent2 received proper System messages (ch05 feature)
	if prov2.lastReq.System.Stable == "" {
		t.Error("Request.System.Stable 不应为空（系统提示已模块化装配）")
	}
}

// ─── 场景 F：Plan 工具集（AC13）───

func TestAgent_PlanMode(t *testing.T) {
	// 用默认 registry（read/glob/grep 只读，write/edit/bash 不是）
	fullReg := tool.NewDefaultRegistry()

	prov := &fakeProvider{name: "test", model: "test", script: [][]llm.StreamEvent{
		makeScript([]string{"planning..."}, nil, nil),
	}}

	agent := New(prov, fullReg, "test", newTestEngine(t))
	conv := &conversation.Conversation{}
	conv.AddUser("plan something")

	ctx := context.Background()
	evCh := agent.Run(ctx, conv, permission.ModePlan)
	for range evCh {
		// 消费事件
	}

	// 断言 fake 收到的 tools 仅只读
	for _, def := range prov.lastReq.Tools {
		if def.Name == "write_file" || def.Name == "edit_file" || def.Name == "bash" {
			t.Errorf("Plan Mode 不应包含 %s", def.Name)
		}
	}
	hasRead := false
	for _, def := range prov.lastReq.Tools {
		if def.Name == "read_file" || def.Name == "glob" || def.Name == "grep" {
			hasRead = true
		}
	}
	if !hasRead {
		t.Error("Plan Mode 应包含只读工具")
	}

	// 断言 System.Stable 非空（ch05：系统提示已模块化装配）
	if prov.lastReq.System.Stable == "" {
		t.Error("Plan Mode 下 System.Stable 不应为空")
	}
}

// ─── ch05 新增：规划模式 reminder 按轮次注入（AC9/F7）───

func TestAgent_PlanModeReminderIter1Full(t *testing.T) {
	fullReg := tool.NewDefaultRegistry()

	// 只运行 1 轮（无工具调用直接完成）→ iter=1 的 reminder 应为完整版
	script := [][]llm.StreamEvent{
		makeScript([]string{"plan done"}, nil, nil),
	}

	prov := &fakeProvider{name: "test", model: "test", script: script}
	agent := New(prov, fullReg, "test", newTestEngine(t))
	conv := &conversation.Conversation{}
	conv.AddUser("plan this")

	ctx := context.Background()
	evCh := agent.Run(ctx, conv, permission.ModePlan)
	for range evCh {
	}

	// iter=1（唯一一轮）应注入完整提醒
	if prov.lastReq.Reminder == "" {
		t.Error("Plan Mode 应注入 Reminder")
	}
	if !strings.Contains(prov.lastReq.Reminder, "<system-reminder>") {
		t.Error("Reminder 应包含 system-reminder 标签")
	}
	if !strings.Contains(prov.lastReq.Reminder, "PLAN MODE") {
		t.Errorf("首轮 reminder 应包含 PLAN MODE 文本，实际: %q", prov.lastReq.Reminder)
	}
}

// ─── ch05 新增：多轮 reminder 证明 iter1 完整 / 后续精简 ───
// 由于 fakeProvider 只记录最后一轮的 req，这里通过两轮脚本验证：
// 第一轮有 tool call 触发 iter2，第二轮（iter2）为精简版。

func TestAgent_PlanModeReminderIterationRhythm(t *testing.T) {
	fullReg := tool.NewDefaultRegistry()

	// 第一轮返回工具调用（模拟需要多步调研），第二轮纯文本完成
	readCall := []llm.ToolCall{{
		ID: "r1", Name: "read_file", Input: json.RawMessage(`{"path":"/tmp/x"}`),
	}}

	script := [][]llm.StreamEvent{
		makeScript(nil, readCall, nil),
		makeScript([]string{"final plan"}, nil, nil),
	}

	prov := &fakeProvider{name: "test", model: "test", script: script}
	agent := New(prov, fullReg, "test", newTestEngine(t))
	conv := &conversation.Conversation{}
	conv.AddUser("plan multi-step")

	ctx := context.Background()
	for range agent.Run(ctx, conv, permission.ModePlan) {
	}

	// iter=2, (2-1)%4=1≠0 → 精简版
	if prov.lastReq.Reminder == "" {
		t.Error("Plan Mode iter2 也应注入 Reminder")
	}
	// 精简版不应包含完整长文本中的特征句子
	if strings.Contains(prov.lastReq.Reminder, "Produce a clear, step-by-step plan") {
		t.Error("iter2 的 reminder 应为精简版，不应包含完整版长文本")
	}
}

// ─── ch05 新增：reminder 不写入 conv 持久历史（N3）───

func TestAgent_ReminderNotInConversation(t *testing.T) {
	fullReg := tool.NewDefaultRegistry()

	script := [][]llm.StreamEvent{
		makeScript([]string{"plan output"}, nil, nil),
	}

	prov := &fakeProvider{name: "test", model: "test", script: script}
	agent := New(prov, fullReg, "test", newTestEngine(t))
	conv := &conversation.Conversation{}
	conv.AddUser("plan something")

	ctx := context.Background()
	evCh := agent.Run(ctx, conv, permission.ModePlan)
	for range evCh {
	}

	// 验证 conv.Messages() 不包含 reminder 文本
	for _, m := range conv.Messages() {
		if strings.Contains(m.Content, "<system-reminder>") {
			t.Error("持久对话历史不应包含 reminder 文本")
		}
		if strings.Contains(m.Content, "PLAN MODE") {
			t.Error("持久对话历史不应包含 Plan Mode 提醒文本")
		}
	}
}

// ─── ch05 新增：System.Stable 普通/规划一致（F7/N1）───

func TestAgent_SystemStableSameInBothModes(t *testing.T) {
	fullReg := tool.NewDefaultRegistry()

	script := [][]llm.StreamEvent{
		makeScript([]string{"done"}, nil, nil),
	}

	// 普通模式
	prov1 := &fakeProvider{name: "test", model: "test", script: script}
	agent1 := New(prov1, fullReg, "test", newTestEngine(t))
	conv1 := &conversation.Conversation{}
	conv1.AddUser("hello")
	ctx := context.Background()
	for range agent1.Run(ctx, conv1, permission.ModeDefault) {
	}
	stableNormal := prov1.lastReq.System.Stable

	// 规划模式
	prov2 := &fakeProvider{name: "test", model: "test", script: script}
	agent2 := New(prov2, fullReg, "test", newTestEngine(t))
	conv2 := &conversation.Conversation{}
	conv2.AddUser("plan this")
	for range agent2.Run(ctx, conv2, permission.ModePlan) {
	}
	stablePlan := prov2.lastReq.System.Stable

	if stableNormal != stablePlan {
		t.Error("普通模式与规划模式的 System.Stable 应一致（规划提醒已移出系统通道）")
	}
	if stableNormal == "" {
		t.Error("System.Stable 不应为空")
	}
}

// ─── ch05 新增：System.Environment 非空（F2）───

func TestAgent_SystemEnvironmentNotEmpty(t *testing.T) {
	fullReg := tool.NewDefaultRegistry()

	script := [][]llm.StreamEvent{
		makeScript([]string{"ok"}, nil, nil),
	}

	prov := &fakeProvider{name: "test", model: "test-model", script: script}
	agent := New(prov, fullReg, "1.0.0", newTestEngine(t))
	conv := &conversation.Conversation{}
	conv.AddUser("hello")

	ctx := context.Background()
	for range agent.Run(ctx, conv, permission.ModeDefault) {
	}

	env := prov.lastReq.System.Environment
	if env == "" {
		t.Error("System.Environment 不应为空")
	}
	// 环境段应包含关键字段
	if !strings.Contains(env, "平台:") {
		t.Error("Environment 应包含平台信息")
	}
	if !strings.Contains(env, "日期:") {
		t.Error("Environment 应包含日期信息")
	}
	if !strings.Contains(env, "版本: 1.0.0") {
		t.Error("Environment 应包含版本信息")
	}
	if !strings.Contains(env, "模型: test-model") {
		t.Error("Environment 应包含模型信息")
	}
}

// ─── ch05 新增：缓存用量透传（F4）───

func TestAgent_CacheUsageTransmission(t *testing.T) {
	reg := tool.NewRegistry()
	reg.Register(&echoTool{})

	prov := &fakeProvider{name: "test", model: "test", script: [][]llm.StreamEvent{
		makeScript([]string{"done"}, nil, &llm.Usage{
			InputTokens: 100, OutputTokens: 50,
			CacheWrite: 200, CacheRead: 180,
		}),
	}}

	agent := New(prov, reg, "test", newTestEngine(t))
	conv := &conversation.Conversation{}
	conv.AddUser("hello")

	ctx := context.Background()
	evCh := agent.Run(ctx, conv, permission.ModeDefault)
	var got []Event
	for evt := range evCh {
		got = append(got, evt)
	}

	var usageEvent *Usage
	for _, evt := range got {
		if evt.Usage != nil {
			usageEvent = evt.Usage
		}
	}
	if usageEvent == nil {
		t.Fatal("应有 Usage 事件")
	}
	if usageEvent.CacheWrite != 200 {
		t.Errorf("CacheWrite 应为 200，实际 %d", usageEvent.CacheWrite)
	}
	if usageEvent.CacheRead != 180 {
		t.Errorf("CacheRead 应为 180，实际 %d", usageEvent.CacheRead)
	}
}

// ─── 辅助：收集事件类型 ───

func TestAgent_EventTypes(t *testing.T) {
	reg := tool.NewRegistry()
	reg.Register(&echoTool{})

	script := [][]llm.StreamEvent{
		makeScript([]string{"step1"}, []llm.ToolCall{{
			ID: "c1", Name: "echo", Input: json.RawMessage(`{"message":"a"}`),
		}}, &llm.Usage{InputTokens: 10, OutputTokens: 5}),
		makeScript([]string{"final answer"}, nil, &llm.Usage{InputTokens: 20, OutputTokens: 8}),
	}

	prov := &fakeProvider{name: "test", model: "test", script: script}
	agent := New(prov, reg, "test", newTestEngine(t))
	conv := &conversation.Conversation{}
	conv.AddUser("test")

	ctx := context.Background()
	evCh := agent.Run(ctx, conv, permission.ModeDefault)
	var got []Event
	for evt := range evCh {
		got = append(got, evt)
	}

	// 验证事件类型覆盖：Text、Tool、Usage、Iter、Done
	hasText := false
	hasTool := false
	hasUsage := false
	hasIter := false
	hasDone := false
	for _, evt := range got {
		if evt.Text != "" {
			hasText = true
		}
		if evt.Tool != nil {
			hasTool = true
		}
		if evt.Usage != nil {
			hasUsage = true
		}
		if evt.Iter > 0 {
			hasIter = true
		}
		if evt.Done {
			hasDone = true
		}
	}

	if !hasText {
		t.Error("应包含 Text 事件")
	}
	if !hasTool {
		t.Error("应包含 Tool 事件")
	}
	if !hasUsage {
		t.Error("应包含 Usage 事件")
	}
	if !hasIter {
		t.Error("应包含 Iter 事件")
	}
	if !hasDone {
		t.Error("应包含 Done 事件")
	}
}

// otherROTool 第二个只读插桩（不同工具名，避免注册覆盖）
type otherROTool struct {
	executed   *atomic.Int32
	concurrent *atomic.Int32
}

func (t *otherROTool) Name() string        { return "other_ro_tool" }
func (t *otherROTool) Description() string { return "另一个只读插桩" }
func (t *otherROTool) ReadOnly() bool      { return true }
func (t *otherROTool) Parameters() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{}}
}
func (t *otherROTool) Execute(ctx context.Context, args json.RawMessage) tool.Result {
	_ = t.concurrent.Add(1)
	defer t.concurrent.Add(-1)
	t.executed.Add(1)
	time.Sleep(50 * time.Millisecond)
	return tool.Result{Content: "other_ro_done"}
}

// ─── echoTool（测试用，复用 ch03 实现）───

type echoTool struct{}

func (t *echoTool) Name() string        { return "echo" }
func (t *echoTool) Description() string { return "回显输入" }
func (t *echoTool) ReadOnly() bool      { return true } // echo 本身无副作用，归只读避免权限 Ask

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

// ─── 竞争检测辅助 ───

func TestAgent_ConcurrentExecutionNoRace(t *testing.T) {
	// 这个测试通过 -race 运行时会自动检测数据竞争
	reg := tool.NewRegistry()
	// 注册多个只读工具
	for i := 0; i < 5; i++ {
		reg.Register(&roTool{executed: &atomic.Int32{}, concurrent: &atomic.Int32{}})
	}

	calls := make([]llm.ToolCall, 5)
	for i := range calls {
		calls[i] = llm.ToolCall{
			ID:    "c" + string(rune('a'+i)),
			Name:  "ro_tool",
			Input: json.RawMessage(`{}`),
		}
	}

	script := [][]llm.StreamEvent{
		makeScript(nil, calls, nil),
		makeScript([]string{"done"}, nil, nil),
	}

	prov := &fakeProvider{name: "test", model: "test", script: script}
	agent := New(prov, reg, "test", newTestEngine(t))
	conv := &conversation.Conversation{}
	conv.AddUser("test")

	ctx := context.Background()
	evCh := agent.Run(ctx, conv, permission.ModeDefault)
	for range evCh {
	}
}

// ─── 流出错（AC5）───

func TestAgent_StreamError(t *testing.T) {
	reg := tool.NewRegistry()
	reg.Register(&echoTool{})

	errSentinel := &testError{msg: "stream broke"}

	script := [][]llm.StreamEvent{
		{{Err: errSentinel}},
	}

	prov := &fakeProvider{name: "test", model: "test", script: script}
	agent := New(prov, reg, "test", newTestEngine(t))
	conv := &conversation.Conversation{}
	conv.AddUser("test")

	ctx := context.Background()
	evCh := agent.Run(ctx, conv, permission.ModeDefault)
	var got []Event
	for evt := range evCh {
		got = append(got, evt)
	}

	hasErr := false
	for _, evt := range got {
		if evt.Err != nil {
			hasErr = true
		}
	}
	if !hasErr {
		t.Error("应收到 Err 事件")
	}

	// conv 应保持合法（末尾为 assistant）
	if conv.LastRole() != llm.RoleAssistant {
		t.Errorf("流出错后最后一条消息角色应为 assistant，实际 %s", conv.LastRole())
	}
}

type testError struct{ msg string }

func (e *testError) Error() string { return e.msg }

// ─── 迭代顺序验证（N3）───

func TestAgent_IterationOrderInScrollback(t *testing.T) {
	// 验证事件按序发出：Iter=1 → preamble → ToolStart → ToolEnd → Usage → Iter=2 → final → Done
	reg := tool.NewRegistry()
	reg.Register(&echoTool{})

	script := [][]llm.StreamEvent{
		makeScript([]string{"preamble"}, []llm.ToolCall{{
			ID: "c1", Name: "echo", Input: json.RawMessage(`{"message":"x"}`),
		}}, &llm.Usage{InputTokens: 10, OutputTokens: 5}),
		makeScript([]string{"final"}, nil, &llm.Usage{InputTokens: 12, OutputTokens: 3}),
	}

	prov := &fakeProvider{name: "test", model: "test", script: script}
	agent := New(prov, reg, "test", newTestEngine(t))
	conv := &conversation.Conversation{}
	conv.AddUser("test")

	ctx := context.Background()
	evCh := agent.Run(ctx, conv, permission.ModeDefault)
	var got []Event
	for evt := range evCh {
		got = append(got, evt)
	}

	// 构建阶段序列
	var phases []string
	for _, evt := range got {
		switch {
		case evt.Iter > 0:
			phases = append(phases, "Iter")
		case evt.Tool != nil && evt.Tool.Phase == PhaseStart:
			phases = append(phases, "ToolStart")
		case evt.Tool != nil && evt.Tool.Phase == PhaseEnd:
			phases = append(phases, "ToolEnd")
		case evt.Usage != nil:
			phases = append(phases, "Usage")
		case evt.Done:
			phases = append(phases, "Done")
		case evt.Text != "":
			phases = append(phases, "Text")
		}
	}

	// 验证迭代顺序：Iter → Text(preamble) → Usage → ToolStart → ToolEnd → Iter → Text(final) → Usage → Done
	// （Usage 在 streamOnce 返回后立即发出，早于工具执行）
	expected := []string{
		"Iter", "Text", "Usage", "ToolStart", "ToolEnd",
		"Iter", "Text", "Usage", "Done",
	}
	if len(phases) != len(expected) {
		t.Fatalf("阶段数不匹配: got %d want %d, got=%v", len(phases), len(expected), phases)
	}
	for i := range expected {
		if phases[i] != expected[i] {
			t.Errorf("阶段[%d] 应为 %s，实际 %s", i, expected[i], phases[i])
		}
	}
}
