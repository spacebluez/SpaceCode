package permission

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"

	"spacecode/internal/llm"
)

// Settings 单个 YAML 权限配置文件的顶层结构。
type Settings struct {
	DefaultMode string `yaml:"defaultMode"`
	Permissions struct {
		Allow []string `yaml:"allow"`
		Deny  []string `yaml:"deny"`
	} `yaml:"permissions"`
}

// loadSettings 从路径读取并解析权限配置文件。
// 文件不存在 → 空 Settings、nil err。
// YAML 格式非法 → 零值 Settings + err（调用方据此降级跳过，N5）。
func loadSettings(path string) (Settings, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return Settings{}, nil
		}
		return Settings{}, err
	}

	var s Settings
	if err := yaml.Unmarshal(data, &s); err != nil {
		return Settings{}, fmt.Errorf("解析权限配置 %s 失败: %w", path, err)
	}
	return s, nil
}

// toRuleSet 将 Settings 的 allow/deny 列表转换为 RuleSet。
// 非法条目跳过并降级（N5）。
func toRuleSet(s Settings) RuleSet {
	var rs RuleSet
	for _, raw := range s.Permissions.Allow {
		r, ok := parseRule(raw)
		if !ok {
			continue // 跳过非法条目
		}
		r.Allow = true
		rs.allow = append(rs.allow, r)
	}
	for _, raw := range s.Permissions.Deny {
		r, ok := parseRule(raw)
		if !ok {
			continue // 跳过非法条目
		}
		r.Allow = false
		rs.deny = append(rs.deny, r)
	}
	return rs
}

// friendlyName 将内部工具名转换为面向用户的友好名。
// 未知名原样返回。
func friendlyName(internal string) string {
	switch internal {
	case "bash":
		return "Bash"
	case "read_file":
		return "Read"
	case "write_file":
		return "Write"
	case "edit_file":
		return "Edit"
	case "glob":
		return "Glob"
	case "grep":
		return "Grep"
	default:
		return internal
	}
}

// categorize 根据工具内部名与只读标志判定工具类别（N7）。
// readOnly=true 优先，一律归 CategoryRead。
// 否则：write_file/edit_file→CategoryWrite；其余（含 bash、未知）→CategoryExec。
func categorize(internal string, readOnly bool) Category {
	if readOnly {
		return CategoryRead
	}
	switch internal {
	case "write_file", "edit_file":
		return CategoryWrite
	default:
		// bash 与未知工具一律归 CategoryExec
		return CategoryExec
	}
}

// extractTarget 从工具调用中提取判定目标。
// 文件类工具提取 path，命令执行提取 command。
// 返回 (target, isFile, ok)：ok=false 表示解析失败或缺必填字段。
func extractTarget(call llm.ToolCall) (target string, isFile bool, ok bool) {
	// 确定工具是否文件类（先于 JSON 解析，以正确处理解析失败场景）
	switch call.Name {
	case "read_file", "write_file", "edit_file", "glob", "grep":
		isFile = true
	}

	// 尝试解析 JSON 参数
	var params map[string]any
	if err := json.Unmarshal(call.Input, &params); err != nil {
		return "", isFile, false
	}

	switch call.Name {
	case "read_file", "write_file", "edit_file":
		p, exists := params["path"]
		if !exists {
			return "", true, false // 文件类缺 path → Deny
		}
		pathStr, ok := p.(string)
		if !ok || pathStr == "" {
			return "", true, false
		}
		return pathStr, true, true

	case "glob", "grep":
		// 提取搜索根目录；空 → "."
		p, exists := params["path"]
		if !exists {
			return ".", true, true // 缺 path 默认搜索根为当前目录
		}
		pathStr, ok := p.(string)
		if !ok {
			return ".", true, true
		}
		if pathStr == "" {
			pathStr = "."
		}
		return pathStr, true, true

	case "bash":
		cmd, exists := params["command"]
		if !exists {
			return "", false, false // bash 缺 command → 仍可走 pipeline（不命中黑名单，落 Ask）
		}
		cmdStr, ok := cmd.(string)
		if !ok {
			return "", false, false
		}
		return cmdStr, false, true

	default:
		// 未知工具 → 不提取目标，走 Exec 类 Ask
		return "", false, false
	}
}

// userHomeSettingsPath 返回用户级配置文件路径。
func userHomeSettingsPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".spacecode", "settings.yaml"), nil
}

// projectSettingsPath 返回项目级配置文件路径。
func projectSettingsPath(root string) string {
	return filepath.Join(root, ".spacecode", "settings.yaml")
}

// localSettingsPath 返回本地级配置文件路径。
func localSettingsPath(root string) string {
	return filepath.Join(root, ".spacecode", "settings.local.yaml")
}

// escapeGlob 转义字符串中的 glob 元字符，使规则保持精确匹配。
func escapeGlob(s string) string {
	// 将 * 和 ? 转义为字面量，防止规则被错误泛化
	s = strings.ReplaceAll(s, "\\", "\\\\")
	s = strings.ReplaceAll(s, "*", "\\*")
	s = strings.ReplaceAll(s, "?", "\\?")
	s = strings.ReplaceAll(s, "[", "\\[")
	return s
}
