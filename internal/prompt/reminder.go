package prompt

import "fmt"

// SystemReminder 用 <system-reminder> 标签包裹补充指令正文。
// 标签语义让模型理解这是系统补充上下文而非用户提问，不针对它直接回复。
func SystemReminder(body string) string {
	return fmt.Sprintf("<system-reminder>\n%s\n</system-reminder>", body)
}

// planReminderFull 是完整的规划模式提醒，在首轮与间隔轮次注入。
const planReminderFull = `You are currently in PLAN MODE. You may use ONLY the read-only tools (read_file, glob, grep) to investigate the codebase. You must NOT write files, edit files, or run shell commands. Produce a clear, step-by-step plan for the task, then stop and wait for the user to approve it with /do before doing any work.`

// planReminderConcise 是精简的规划模式提醒，在非间隔轮次注入。
const planReminderConcise = `Plan mode active — read-only tools only. Continue investigating or produce your plan.`

// PlanReminder 返回规划模式的本轮系统提醒。
// full=true 返回完整版（首轮或间隔轮次），full=false 返回精简版（其余轮次）。
// 返回内容已用 <system-reminder> 标签包裹。
func PlanReminder(full bool) string {
	if full {
		return SystemReminder(planReminderFull)
	}
	return SystemReminder(planReminderConcise)
}
