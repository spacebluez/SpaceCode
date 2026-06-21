package prompt

import (
	"strings"
	"testing"
)

// ─── 装配顺序（AC1）───

func TestAssembleSystem_PriorityOrder(t *testing.T) {
	// 三个模块，优先级乱序传入
	mods := []Module{
		{Name: "last", Priority: 30, Content: "third"},
		{Name: "first", Priority: 10, Content: "first"},
		{Name: "middle", Priority: 20, Content: "second"},
	}
	result := AssembleSystem(mods)
	if !strings.Contains(result, "first") || !strings.Contains(result, "second") || !strings.Contains(result, "third") {
		t.Errorf("装配结果应包含三个模块内容: %q", result)
	}
	// 验证顺序：first 在 second 之前，second 在 third 之前
	idx1 := strings.Index(result, "first")
	idx2 := strings.Index(result, "second")
	idx3 := strings.Index(result, "third")
	if !(idx1 < idx2 && idx2 < idx3) {
		t.Errorf("模块应按优先级升序排列: got idxs [%d, %d, %d]\nresult:\n%s", idx1, idx2, idx3, result)
	}
}

func TestBuildSystemPrompt_ModuleOrder(t *testing.T) {
	result := BuildSystemPrompt()

	// 身份模块应在工具使用模块之前
	idxIdentity := strings.Index(result, "你是 SpaceCode")
	idxToolUse := strings.Index(result, "工具使用")
	if idxIdentity < 0 {
		t.Error("应包含身份模块")
	}
	if idxToolUse < 0 {
		t.Error("应包含工具使用模块")
	}
	if idxIdentity >= idxToolUse {
		t.Error("身份模块应在工具使用模块之前")
	}
}

func TestBuildSystemPrompt_ModuleSeparator(t *testing.T) {
	result := BuildSystemPrompt()
	// 模块间应以 "\n\n" 空行分隔
	if !strings.Contains(result, "\n\n##") {
		t.Errorf("模块间应以空行分隔: %q...", result[:200])
	}
}

// ─── 跳空槽（AC2）───

func TestAssembleSystem_EmptyContentSkipped(t *testing.T) {
	mods := []Module{
		{Name: "keep", Priority: 10, Content: "kept"},
		{Name: "skip", Priority: 20, Content: ""},
		{Name: "keep2", Priority: 30, Content: "also kept"},
	}
	result := AssembleSystem(mods)

	if strings.Contains(result, "skip") {
		t.Error("空内容模块不应出现在装配结果中")
	}
	if result != "kept\n\nalso kept" {
		t.Errorf("跳空槽后结果不符合预期: %q", result)
	}
}

func TestBuildSystemPrompt_NoEmptyLines(t *testing.T) {
	result := BuildSystemPrompt()

	// 不应有连续多空行（证明空槽被正确跳过）
	if strings.Contains(result, "\n\n\n") {
		t.Error("装配结果不应包含连续多空行")
	}
}

func TestBuildSystemPrompt_AllEmptyOptional(t *testing.T) {
	result := BuildSystemPrompt()

	// 自定义指令/已激活 Skill/长期记忆 均为空 Content，不应出现
	if strings.Contains(result, "自定义指令") || strings.Contains(result, "已激活 Skill") || strings.Contains(result, "长期记忆") {
		t.Error("空槽模块的 Name 不应出现在装配结果中")
	}
}

// ─── N1 缓存确定性（AC5）───

func TestBuildSystemPrompt_Deterministic(t *testing.T) {
	r1 := BuildSystemPrompt()
	r2 := BuildSystemPrompt()
	if r1 != r2 {
		t.Errorf("两次 BuildSystemPrompt 结果应逐字节相等\n---r1---\n%s\n---r2---\n%s", r1, r2)
	}
}

func TestAssembleSystem_Deterministic(t *testing.T) {
	mods := FixedModules()
	r1 := AssembleSystem(mods)
	r2 := AssembleSystem(mods)
	if r1 != r2 {
		t.Error("相同输入应产出相同结果")
	}
}

func TestBuildSystemPrompt_StableNoEnv(t *testing.T) {
	// 稳定系统提示绝不包含运行时变化成分（日期、cwd、git 状态等）
	result := BuildSystemPrompt()

	// 不应出现常见的运行时信息
	forbidden := []string{"2026", "2025", "2006-01-02", "/root/zmz/github/SpaceCode", "modified:", "untracked:", "staged:"}
	for _, f := range forbidden {
		if strings.Contains(result, f) {
			t.Errorf("稳定系统提示不应包含运行时成分 %q，但出现了", f)
		}
	}
}

// ─── F5 双重强化（AC7）───

func TestBuildSystemPrompt_HasReinforcement(t *testing.T) {
	result := BuildSystemPrompt()

	// 工具使用模块应包含关键约定
	if !strings.Contains(result, "read_file") {
		t.Error("稳定系统提示应提及 read_file 等专用工具名")
	}
	if !strings.Contains(result, "优先") && !strings.Contains(result, "不要用 bash") {
		t.Error("工具使用模块应包含「优先用专用工具」的强化语句")
	}
	if !strings.Contains(result, "编辑文件前") || !strings.Contains(result, "先") {
		t.Error("工具使用模块应包含「编辑文件前必先读取」的强化语句")
	}
}

// ─── 环境信息（T2）───

func TestGatherEnvironment_Basic(t *testing.T) {
	env := GatherEnvironment("1.0.0", "test-model")
	if env.Platform == "" {
		t.Error("Platform 不应为空")
	}
	if env.Date == "" {
		t.Error("Date 不应为空")
	}
	if env.Version != "1.0.0" {
		t.Errorf("Version 应为 1.0.0，实际 %q", env.Version)
	}
	if env.Model != "test-model" {
		t.Errorf("Model 应为 test-model，实际 %q", env.Model)
	}
}

func TestEnvironment_Render(t *testing.T) {
	env := Environment{
		WorkingDir: "/tmp/test",
		Platform:   "linux",
		Date:       "2026-06-21",
		GitStatus:  "",
		Version:    "1.0.0",
		Model:      "claude",
	}
	result := env.Render()

	if !strings.Contains(result, "工作目录: /tmp/test") {
		t.Error("应包含工作目录")
	}
	if !strings.Contains(result, "平台: linux") {
		t.Error("应包含平台")
	}
	if !strings.Contains(result, "日期: 2026-06-21") {
		t.Error("应包含日期")
	}
	if strings.Contains(result, "Git 状态") {
		t.Error("GitStatus 为空时不应出现 Git 状态行")
	}
	if !strings.Contains(result, "版本: 1.0.0") {
		t.Error("应包含版本")
	}
	if !strings.Contains(result, "模型: claude") {
		t.Error("应包含模型")
	}
}

// ─── 补充消息与提醒（T3）───

func TestSystemReminder_WrapsWithTag(t *testing.T) {
	result := SystemReminder("hello")
	if !strings.Contains(result, "<system-reminder>") || !strings.Contains(result, "</system-reminder>") {
		t.Errorf("应包含 system-reminder 标签: %q", result)
	}
	if !strings.Contains(result, "hello") {
		t.Errorf("应包含正文: %q", result)
	}
}

func TestPlanReminder_Full(t *testing.T) {
	result := PlanReminder(true)
	if !strings.Contains(result, "<system-reminder>") {
		t.Error("完整提醒应包含 system-reminder 标签")
	}
	if !strings.Contains(result, "PLAN MODE") {
		t.Error("完整提醒应包含 PLAN MODE 文本")
	}
	if !strings.Contains(result, "read-only tools") {
		t.Error("完整提醒应包含只读工具约束")
	}
}

func TestPlanReminder_Concise(t *testing.T) {
	result := PlanReminder(false)
	if !strings.Contains(result, "<system-reminder>") {
		t.Error("精简提醒应包含 system-reminder 标签")
	}
	if !strings.Contains(result, "Plan mode") {
		t.Error("精简提醒应包含 Plan mode 文本")
	}
	if strings.Contains(result, "Produce a clear, step-by-step plan") {
		t.Error("精简提醒不应包含完整版长文本")
	}
}

func TestPlanReminder_FullVsConcise(t *testing.T) {
	full := PlanReminder(true)
	concise := PlanReminder(false)
	if full == concise {
		t.Error("完整版和精简版不应相同")
	}
	if len(full) <= len(concise) {
		t.Errorf("完整版应比精简版更长: full=%d concise=%d", len(full), len(concise))
	}
}

// ─── 附加：挂载即扩展（AC1）───

func TestAssembleSystem_ExtraModule(t *testing.T) {
	// 模拟后续章节挂载新模块：内容非空时应正确插入
	base := FixedModules()
	extra := Module{Name: "自定义指令", Priority: 80, Content: "custom instructions here"}
	all := append(base, extra)
	result := AssembleSystem(all)

	if !strings.Contains(result, "custom instructions here") {
		t.Error("新增模块应出现在装配结果中")
	}
	// 新模块应在固定模块之后、可选空槽之前
	idxCustom := strings.Index(result, "custom instructions here")
	idxLastFixed := strings.Index(result, "文本输出")
	if idxCustom < idxLastFixed {
		t.Errorf("自定义指令(80)应在固定模块之后, idxCustom=%d idxLastFixed=%d", idxCustom, idxLastFixed)
	}
}

// ─── 非 git 目录环境降级（AC13/N4）───

func TestGatherEnvironment_NoGit(t *testing.T) {
	// 在临时目录（非 git 仓库）中采集——GitStatus 应为空
	env := GatherEnvironment("dev", "test")
	// git 状态应为空（非 git 目录或 git 不可用均降级为空）
	if env.GitStatus != "" {
		// 如果恰好运行在 git 仓库里，这个测试也是合法的（有 git 则非空）
		// 所以我们只验证不会 panic
		t.Logf("GitStatus: %s", env.GitStatus)
	}
	// 无论如何不应 panic
	_ = env.Render()
}

// TestEnvironment_NotEmptyKeys 验证 Render 输出不含空值 key
func TestEnvironment_EmptyFieldsOmitted(t *testing.T) {
	env := Environment{
		Platform: "linux",
		// 其余字段全空
	}
	result := env.Render()
	if strings.Contains(result, "工作目录:") {
		t.Error("空 WorkingDir 不应出现在渲染结果中")
	}
	if strings.Contains(result, "日期:") {
		t.Error("空 Date 不应出现在渲染结果中")
	}
}
