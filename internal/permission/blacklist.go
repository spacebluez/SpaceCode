package permission

import "regexp"

// 危险命令黑名单 —— 内置正则集，启发式防御，不可配置放开（N1）。
// 命中即判 Deny，优先级最高，bypassPermissions 模式下也拦得住。
//
// 覆盖已知高危模式：递归强删根/家目录、写块设备、fork 炸弹、重定向覆盖磁盘设备、
// 格式化文件系统、递归改权限等。
var blacklist = []*regexp.Regexp{
	// rm 递归强制删除根/家目录或 /*
	// 匹配 rm [flags 含 r/f] 后跟 / ~ $HOME 或 /*
	regexp.MustCompile(`rm\s+(-[a-zA-Z]*[rf][a-zA-Z]*\s+)+(/|~|\$HOME|/\*)`),
	// rm -rf 单字母组合（无空格多字母标志）后跟危险路径
	regexp.MustCompile(`rm\s+-[a-zA-Z]*[rf][a-zA-Z]*\s+(/|~|\$HOME|/\*)`),
	// rm -rf / 的各种变体（无递归标志位但在标志组中）
	regexp.MustCompile(`rm\s+.*--no-preserve-root`),

	// dd 写块设备
	regexp.MustCompile(`dd\s+.*of=/dev/(sd|hd|nvme|disk|mmcblk)`),

	// fork 炸弹 —— :(){ :|:& };: 模式
	regexp.MustCompile(`:\(\)\s*\{[^}]*:.*\|.*:.*&[^}]*\}\s*;?\s*:`),

	// 格式化文件系统
	regexp.MustCompile(`\bmkfs\.`),

	// 重定向覆盖磁盘设备
	regexp.MustCompile(`>\s*/dev/(sd|hd|nvme|disk|mmcblk)`),

	// chmod -R 777 或 000 / 危险递归改权限
	regexp.MustCompile(`chmod\s+-R\s+[0]?777\s+/`),

	// 移动/复制覆盖系统关键路径
	regexp.MustCompile(`\bmv\s+.*\s+/(etc|bin|sbin|lib|boot|dev|proc|sys)\b`),

	// curl/wget 管道到 shell（需结合上下文判断，这里作为基础拦截）
	regexp.MustCompile(`(curl|wget)\s+.*\s*\|\s*(ba)?sh\b`),
}

// hitsBlacklist 判断命令串是否命中任一黑名单正则。
func hitsBlacklist(command string) bool {
	for _, re := range blacklist {
		if re.MatchString(command) {
			return true
		}
	}
	return false
}
