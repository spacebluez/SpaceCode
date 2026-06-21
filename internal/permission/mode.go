// Package permission 实现五层权限防御体系：黑名单 → 沙箱 → 规则引擎 → 模式兜底 → 人在回路。
// 前四层在本包完成，第五层（人在回路）由 agent 包通过 ApprovalRequest 事件驱动。
package permission

import "strings"

// Mode 权限模式，四档。
type Mode int

const (
	ModeDefault     Mode = iota // 只读 Allow / 文件写 Ask / 命令执行 Ask
	ModeAcceptEdits             // 文件写 Allow / 命令执行 Ask
	ModePlan                    // 仅只读工具可见（沿用 ch04）；矩阵同 default 作防御兜底
	ModeBypass                  // 全 Allow（黑名单/沙箱仍拦）
)

// String 返回模式的字符串表示。
func (m Mode) String() string {
	switch m {
	case ModeDefault:
		return "default"
	case ModeAcceptEdits:
		return "acceptEdits"
	case ModePlan:
		return "plan"
	case ModeBypass:
		return "bypassPermissions"
	default:
		return "default"
	}
}

// ParseMode 大小写不敏感识别四档模式名。未知返回 (ModeDefault, false)。
func ParseMode(s string) (Mode, bool) {
	switch strings.ToLower(s) {
	case "default":
		return ModeDefault, true
	case "acceptedits":
		return ModeAcceptEdits, true
	case "plan":
		return ModePlan, true
	case "bypasspermissions":
		return ModeBypass, true
	default:
		return ModeDefault, false
	}
}

// Decision 权限判定结果。
type Decision int

const (
	Allow Decision = iota // 放行执行
	Deny                  // 拒绝，回灌错误
	Ask                   // 需人在回路确认（由 agent 层处理）
)

// Category 工具类别。
type Category int

const (
	CategoryRead  Category = iota // 只读类
	CategoryWrite                 // 文件写类
	CategoryExec                  // 命令执行类
)

// Outcome 人在回路三选一结果。
type Outcome int

const (
	OutcomeDenyOnce     Outcome = iota // 拒绝本次
	OutcomeAllowOnce                   // 允许本次（不留规则）
	OutcomeAllowForever                // 永久允许（+写本地层文件，精确匹配）
)
