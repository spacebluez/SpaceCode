// Package prompt 提供内置 system prompt 与启动横幅。
package prompt

import "fmt"

// SystemPrompt 是每次对话请求中注入的内置 system prompt。
const SystemPrompt = `你是 SpaceCode，一个终端 AI 编程助手。你运行在用户的终端中，能帮助用户完成各类编程与文本任务。

## 行为准则
- 用简洁清晰的中文回复。
- 如果用户问了编程相关问题，优先给出可直接运行的代码。
- 保持对话聚焦用户的实际需求，避免过度延伸。`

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
