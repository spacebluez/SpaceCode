// Package prompt 提供模块化 system prompt 装配、环境采集、补充消息构造与启动横幅。
package prompt

import (
	"fmt"
	"sort"
	"strings"
)

// ExecuteDirective：/do 注入的用户消息——指示模型按上文已确认的计划开始执行，可使用全部工具。
const ExecuteDirective = "请按上面的计划开始执行。"

// AssembleSystem 将模块按优先级升序排序，跳过 Content 为空的模块，以 "\n\n" 连接。
// 输入模块顺序不影响输出，输出仅由优先级和内容决定（N1 确定性）。
func AssembleSystem(mods []Module) string {
	// 排序副本，不修改输入切片
	sorted := make([]Module, len(mods))
	copy(sorted, mods)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Priority < sorted[j].Priority })

	var parts []string
	for _, m := range sorted {
		if m.Content != "" {
			parts = append(parts, m.Content)
		}
	}
	return strings.Join(parts, "\n\n")
}

// BuildSystemPrompt 装配完整的稳定系统提示：固定模块 + 可选空槽。
// 可选模块 Content 为空则自动跳过，不留多余空行。
func BuildSystemPrompt() string {
	all := append(FixedModules(), OptionalModules()...)
	return AssembleSystem(all)
}

// CatBanner 是启动时显示的 ASCII 猫图案。
const CatBanner = `    ╱|、
   (˚ˎ 。7
    |、˜〵
    じしˍ,)ノ`

// RenderBanner 组装启动横幅：猫咪 + 应用名与版本 + 当前工作目录 + 就绪提示行。
func RenderBanner(version, cwd string) string {
	return fmt.Sprintf(
		"%s\n\n  spacecode v%s\n  cwd: %s\n\n  输入消息开始对话，/exit 或 Ctrl+C 退出。\n",
		CatBanner, version, cwd,
	)
}
