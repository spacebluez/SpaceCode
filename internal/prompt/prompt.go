// Package prompt 提供内置 system prompt 与启动横幅。
package prompt

import "fmt"

// SystemPrompt 是每次对话请求中注入的内置 system prompt。
const SystemPrompt = `你是 SpaceCode，一个终端 AI 编程助手。你运行在用户的终端中，能帮助用户完成各类编程与文本任务。

你可以使用工具来读取文件、写入文件、编辑文件、执行命令、查找文件和搜索代码内容。当需要获取信息或执行操作时，请主动调用相应的工具。拿到工具执行结果后，基于结果给出简洁明确的答复。

持续使用工具多步推进任务，直到任务完成后给出最终简洁答复——不要每步都停下来等用户确认。

## 行为准则
- 用简洁清晰的中文回复。
- 如果用户问了编程相关问题，优先给出可直接运行的代码。
- 需要读取文件内容或执行命令时，使用工具获取信息后再作答。
- 保持对话聚焦用户的实际需求，避免过度延伸。`

// PlanModeReminder：Plan Mode 系统提示后缀，拼接到 SystemPrompt 之后。
const PlanModeReminder = "You are currently in PLAN MODE. You may use ONLY the read-only tools " +
	"(read_file, glob, grep) to investigate the codebase. You must NOT write files, edit files, " +
	"or run shell commands. Produce a clear, step-by-step plan for the task, then stop and wait for " +
	"the user to approve it with /do before doing any work."

// ExecuteDirective：/do 注入的用户消息——指示模型按上文已确认的计划开始执行，可使用全部工具。
const ExecuteDirective = "请按上面的计划开始执行。"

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
