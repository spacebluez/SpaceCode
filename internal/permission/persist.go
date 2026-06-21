package permission

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"

	"spacecode/internal/llm"
)

// ruleFor 根据一次工具调用生成精确匹配规则（无通配）。
// 返回 (内存 Rule, YAML 串, 是否成功)。
// 解析失败/未知工具/无法计算相对路径 → (Rule{}, "", false)。
func ruleFor(e *Engine, call llm.ToolCall) (Rule, string, bool) {
	friendly := friendlyName(call.Name)
	target, isFile, ok := extractTarget(call)
	if !ok {
		return Rule{}, "", false
	}

	var ruleStr string

	if isFile {
		// 文件类工具：生成友好名(相对路径) 规则
		rel, err := filepath.Rel(e.root, target)
		if err != nil || strings.HasPrefix(rel, "..") {
			return Rule{}, "", false
		}
		// 统一使用 slash 分隔符
		rel = filepath.ToSlash(rel)
		escaped := escapeGlob(rel)
		ruleStr = friendly + "(" + escaped + ")"
	} else {
		// 命令执行类：生成 Bash(精确命令) 规则
		escaped := escapeGlob(target)
		ruleStr = "Bash(" + escaped + ")"
	}

	return Rule{
		Tool:    friendly,
		Pattern: target,
		Allow:   true,
	}, ruleStr, true
}

// PersistLocalAllow 将精确 allow 规则写入本地层配置文件（去重后）。
// 同时同步到内存中的 local RuleSet。
func (e *Engine) PersistLocalAllow(call llm.ToolCall) error {
	_, ruleStr, ok := ruleFor(e, call)
	if !ok || ruleStr == "" {
		return fmt.Errorf("无法为工具调用 %s 生成持久化规则", call.Name)
	}

	// 读取当前本地层配置
	s, _ := loadSettings(e.localPath) // 文件缺失返回空，无 err

	// 去重：检查是否已存在
	for _, existing := range s.Permissions.Allow {
		if strings.TrimSpace(existing) == ruleStr {
			// 已存在，仅同步内存（可能未加载）
			e.syncLocalMemory(s)
			return nil
		}
	}

	// 追加到 allow 列表
	s.Permissions.Allow = append(s.Permissions.Allow, ruleStr)

	// 序列化为 YAML
	data, err := yaml.Marshal(s)
	if err != nil {
		return fmt.Errorf("序列化本地配置失败: %w", err)
	}

	// 确保目录存在
	dir := filepath.Dir(e.localPath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("创建配置目录失败: %w", err)
	}

	// 写文件
	if err := os.WriteFile(e.localPath, data, 0644); err != nil {
		return fmt.Errorf("写入本地配置失败: %w", err)
	}

	// 同步到内存
	e.syncLocalMemory(s)
	return nil
}

// syncLocalMemory 将 Settings 同步到 e.local RuleSet 内存。
func (e *Engine) syncLocalMemory(s Settings) {
	e.local = toRuleSet(s)
}
