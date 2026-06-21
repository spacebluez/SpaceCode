package permission

import (
	"fmt"
	"strings"
)

// Rule 单条权限规则：工具名(模式) → allow 或 deny。
type Rule struct {
	Tool    string // 友好名：Bash/Read/Write/Edit/Glob/Grep
	Pattern string // 模式段；"" 表示匹配该工具全部调用
	Allow   bool   // true=allow，false=deny
}

// RuleSet 单层规则集（一个文件或会话内存层）。
type RuleSet struct {
	allow []Rule
	deny  []Rule
}

// parseRule 解析 "Tool(pattern)" 或 "Tool" 形式的规则串。
// 返回 Rule 与解析是否成功。非法格式（空、括号不配对）返回 false。
func parseRule(s string) (Rule, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return Rule{}, false
	}

	// 找开头括号位置：工具名后紧跟 (
	open := strings.IndexByte(s, '(')
	if open < 0 {
		// 无括号：如 "Bash"、"Read"
		tool := strings.TrimSpace(s)
		if tool == "" {
			return Rule{}, false
		}
		return Rule{Tool: tool, Pattern: ""}, true
	}

	// 有括号：如 "Bash(git *)"、"Write(src/**)"
	close := strings.LastIndexByte(s, ')')
	if close != len(s)-1 || close < open {
		// 括号不配对或不在末尾
		return Rule{}, false
	}

	tool := strings.TrimSpace(s[:open])
	pattern := s[open+1 : close]

	if tool == "" {
		return Rule{}, false
	}

	return Rule{Tool: tool, Pattern: pattern}, true
}

// matchPattern 判断 pattern 是否匹配 target。
// pattern=="" 恒匹配（匹配该工具全部调用）。
// 命令串整串走「命令 glob」：* 匹配任意字符含空格，** 等价 *。
// 文件路径按 slash 分段走 *（段内）/ **（跨段）。
func matchPattern(pattern, target string) bool {
	if pattern == "" {
		return true
	}

	// 判断是命令模式还是文件路径模式：含 "/" 或 "**" 即为路径模式
	isPath := strings.Contains(pattern, "/")

	if isPath {
		return matchPathPattern(pattern, target)
	}
	return matchCommandPattern(pattern, target)
}

// matchCommandPattern 命令 glob：* 匹配任意字符（含空格），其余字面匹配。
// ** 在命令上下文中等价于 *（不解释跨目录段语义）。
func matchCommandPattern(pattern, target string) bool {
	// 将 ** 先统一替换为 *（命令上下文下等价）
	clean := strings.ReplaceAll(pattern, "**", "*")
	return matchGlob(clean, target)
}

// matchPathPattern 文件路径 glob：按 slash 分段，* 匹配段内任意字符，** 匹配跨段。
func matchPathPattern(pattern, target string) bool {
	patParts := splitPath(pattern)
	tgtParts := splitPath(target)
	return matchSegments(patParts, tgtParts)
}

// splitPath 按 "/" 拆分为段，保留空段（如 "a//b"）。
func splitPath(s string) []string {
	if s == "" {
		return []string{}
	}
	return strings.Split(s, "/")
}

// matchSegments 递归匹配路径段。借鉴 tool/glob.go 的思路。
func matchSegments(pat, tgt []string) bool {
	if len(pat) == 0 {
		return len(tgt) == 0
	}

	seg := pat[0]

	if seg == "**" {
		// ** 匹配零个或多个路径段
		// 匹配零段：跳过 **
		if matchSegments(pat[1:], tgt) {
			return true
		}
		// 匹配一段或多段：消耗一个目标段后重试
		for i := 1; i <= len(tgt); i++ {
			if matchSegments(pat[1:], tgt[i:]) {
				return true
			}
		}
		return false
	}

	if len(tgt) == 0 {
		return false
	}

	if !matchGlob(seg, tgt[0]) {
		return false
	}

	return matchSegments(pat[1:], tgt[1:])
}

// matchGlob 单段 glob 匹配：* 匹配任意字符序列（含空），其余字面相等。
func matchGlob(pattern, target string) bool {
	if pattern == "*" {
		return true
	}

	// 不含 * 时直接比较
	if !strings.ContainsRune(pattern, '*') {
		return pattern == target
	}

	// 递归 glob 匹配
	return globMatch(pattern, target)
}

// globMatch 递归 glob 匹配实现。
func globMatch(p, t string) bool {
	if p == "" {
		return t == ""
	}

	switch p[0] {
	case '*':
		// * 可匹配零个或多个字符
		// 匹配零个：跳过 *
		if globMatch(p[1:], t) {
			return true
		}
		// 匹配一个或多个
		return len(t) > 0 && globMatch(p, t[1:])
	default:
		return len(t) > 0 && p[0] == t[0] && globMatch(p[1:], t[1:])
	}
}

// match 在规则集内对 (friendly, target) 进行匹配判定。
// 先遍历 deny 规则（deny 优先），再 allow。返回 (Decision, 是否命中)。
func (rs RuleSet) match(friendly, target string) (Decision, bool) {
	// deny 优先
	for _, r := range rs.deny {
		if r.Tool == friendly && matchPattern(r.Pattern, target) {
			return Deny, true
		}
	}
	// 再 allow
	for _, r := range rs.allow {
		if r.Tool == friendly && matchPattern(r.Pattern, target) {
			return Allow, true
		}
	}
	// 未命中
	return Allow, false // Decision 值无意义，调用方用 bool 判断
}

// ruleString 将规则格式化为 "Tool(pattern)" 或 "Tool" 展示串。
func (r Rule) ruleString() string {
	if r.Pattern == "" {
		return r.Tool
	}
	return fmt.Sprintf("%s(%s)", r.Tool, r.Pattern)
}
