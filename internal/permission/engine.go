package permission

import (
	"regexp"

	"spacecode/internal/llm"
)

// Engine 权限引擎，承载前四层防御与配置。
type Engine struct {
	root      string           // 项目根（绝对、已解析符号链接）
	blacklist []*regexp.Regexp // 内置危险命令正则（不可配，N1）
	user      RuleSet          // 用户级规则（~/.spacecode/settings.yaml）
	project   RuleSet          // 项目级规则（<root>/.spacecode/settings.yaml）
	local     RuleSet          // 本地级规则（<root>/.spacecode/settings.local.yaml）
	localPath string           // 永久放行的写入目标（本地层文件路径）
	startMode Mode             // 启动默认模式（取自配置）
}

// NewEngine 构造权限引擎：解析项目根、加载三层配置、编译黑名单、确定启动模式。
// 配置文件缺失视为空规则集；格式非法时跳过该文件并降级（N5）。
// 唯一可能返回致命 err 的情形是 resolveRoot 失败，此时仍返回非 nil 空规则安全引擎 + err。
func NewEngine(root string) (*Engine, error) {
	e := &Engine{
		blacklist: blacklist,
	}

	// 解析项目根
	resolved, err := resolveRoot(root)
	if err != nil {
		// 致命错：退化为原始入参（main 注入永不为 nil）
		e.root = root
	} else {
		e.root = resolved
	}

	// 加载三层配置
	e.user = e.loadLayer("")
	e.project = e.loadLayer(projectSettingsPath(e.root))
	e.localPath = localSettingsPath(e.root)
	e.local = e.loadLayer(e.localPath)

	// 确定启动默认模式：本地 > 项目 > 用户
	e.startMode = ModeDefault
	for _, modeStr := range []string{
		e.modeFromLayer(e.localPath),
		e.modeFromLayer(projectSettingsPath(e.root)),
		e.modeFromLayer(""), // 用户级
	} {
		if m, ok := ParseMode(modeStr); ok && modeStr != "" {
			e.startMode = m
			break
		}
	}

	return e, err
}

// loadLayer 加载单个配置文件并转为 RuleSet。文件缺失/格式非法 → 空 RuleSet。
func (e *Engine) loadLayer(path string) RuleSet {
	if path == "" {
		// 用户级：需要构造路径
		p, err := userHomeSettingsPath()
		if err != nil {
			return RuleSet{}
		}
		path = p
	}
	s, err := loadSettings(path)
	if err != nil {
		// 格式非法 → 降级为空（N5），不 panic
		return RuleSet{}
	}
	return toRuleSet(s)
}

// modeFromLayer 从单个配置文件读取 defaultMode；文件缺失/格式非法返回空串。
func (e *Engine) modeFromLayer(path string) string {
	if path == "" {
		p, err := userHomeSettingsPath()
		if err != nil {
			return ""
		}
		path = p
	}
	s, err := loadSettings(path)
	if err != nil {
		return ""
	}
	return s.DefaultMode
}

// modeFallback 据 F5 矩阵返回规则未命中时的兜底裁决。只产 Allow 或 Ask。
func modeFallback(mode Mode, cat Category) Decision {
	if cat == CategoryRead || mode == ModeBypass {
		return Allow
	}
	if mode == ModeAcceptEdits && cat == CategoryWrite {
		return Allow
	}
	// default/plan 的 Write/Exec、acceptEdits 的 Exec → Ask
	return Ask
}

// Check 前四层判定流水线（F6）：黑名单 → 沙箱 → 规则 → 模式兜底，短路返回。
// readOnly 由调用方按批类型给定（等价 registry.IsReadOnly）。
// 返回 (裁决, 原因)。Deny/Ask 含可读原因文案，Allow 原因为空。
func (e *Engine) Check(mode Mode, call llm.ToolCall, readOnly bool) (Decision, string) {
	cat := categorize(call.Name, readOnly)
	friendly := friendlyName(call.Name)
	target, isFile, ok := extractTarget(call)

	// ① 黑名单：仅对命令执行类、target 非空时生效（N1，最高优先级）
	if cat == CategoryExec && target != "" && hitsBlacklist(target) {
		return Deny, "命中危险命令黑名单：" + target
	}

	// ② 沙箱：仅对文件类工具生效（N2）
	if isFile {
		if !ok {
			return Deny, "无法解析文件路径参数，安全拒绝"
		}
		if !e.sandboxOK(target) {
			return Deny, "路径在项目目录之外：" + target
		}
	}

	// ③ 规则引擎：local > project > user，就近命中即返回
	for _, rs := range []struct {
		ruleSet RuleSet
		layer   string
	}{
		{e.local, "local"},
		{e.project, "project"},
		{e.user, "user"},
	} {
		if d, hit := rs.ruleSet.match(friendly, target); hit {
			if d == Deny {
				return Deny, "匹配 deny 规则：" + friendly + "(" + target + ")"
			}
			return Allow, ""
		}
	}

	// ④ 模式兜底
	d := modeFallback(mode, cat)
	if d == Ask {
		return Ask, mode.String() + " 模式下 " + categoryLabel(cat) + " 类操作需确认"
	}
	return Allow, ""
}

// StartMode 返回启动默认模式。
func (e *Engine) StartMode() Mode {
	return e.startMode
}

// categoryLabel 返回类别的中文标签。
func categoryLabel(cat Category) string {
	switch cat {
	case CategoryRead:
		return "只读"
	case CategoryWrite:
		return "文件写入"
	case CategoryExec:
		return "命令执行"
	default:
		return "未知"
	}
}

// makeDenyResult 构造结构化被拒工具结果（供 agent 包使用）。
func makeDenyResult(callID, reason string) llm.ToolResult {
	return llm.ToolResult{
		ToolCallID: callID,
		Content:    reason,
		IsError:    true,
	}
}
