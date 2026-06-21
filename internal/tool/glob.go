package tool

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"
)

// globArgs 是 glob 工具的参数结构。
type globArgs struct {
	Pattern string `json:"pattern"` // glob 模式（如 **/*.go），必填
	Path    string `json:"path"`    // 搜索起始目录，可选，默认 "."
}

// globTool 实现文件模式匹配工具。
type globTool struct{}

func (t *globTool) Name() string { return "glob" }
func (t *globTool) Description() string {
	return "按 glob 模式查找匹配的文件路径。支持 ** 跨任意层级目录。"
}
func (t *globTool) ReadOnly() bool { return true }

func (t *globTool) Parameters() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"pattern": map[string]any{
				"type":        "string",
				"description": "glob 匹配模式，如 **/*.go、*_test.go",
			},
			"path": map[string]any{
				"type":        "string",
				"description": "搜索起始目录，默认为当前工作目录",
			},
		},
		"required": []any{"pattern"},
	}
}

func (t *globTool) Execute(ctx context.Context, args json.RawMessage) Result {
	var a globArgs
	if err := json.Unmarshal(args, &a); err != nil {
		return Result{IsError: true, Content: fmt.Sprintf("参数解析失败: %v", err)}
	}
	if a.Pattern == "" {
		return Result{IsError: true, Content: "pattern 参数不能为空"}
	}
	if a.Path == "" {
		a.Path = "."
	}

	var matches []string
	root := a.Path

	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		// 检查 ctx
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		if err != nil {
			return nil // 跳过无法访问的路径
		}

		// 跳过 .git 目录
		if d.IsDir() && d.Name() == ".git" {
			return fs.SkipDir
		}

		// 只匹配文件
		if d.IsDir() {
			return nil
		}

		relPath, err := filepath.Rel(root, path)
		if err != nil {
			relPath = path
		}

		if matchGlob(a.Pattern, relPath) {
			matches = append(matches, relPath)
		}

		return nil
	})

	if err != nil && ctx.Err() != nil {
		return Result{IsError: true, Content: "操作已取消"}
	}

	sort.Strings(matches)

	if len(matches) == 0 {
		return Result{Content: "无匹配文件"}
	}

	// 截断 ≤100 条
	if len(matches) > 100 {
		matches = matches[:100]
		result := strings.Join(matches, "\n") + "\n[truncated: 仅显示前 100 条]"
		return Result{Content: result}
	}

	return Result{Content: strings.Join(matches, "\n")}
}

// matchGlob 实现支持 ** 的 glob 匹配。
// ** 匹配任意层级目录（包括零层）。
func matchGlob(pattern, path string) bool {
	patternParts := splitPattern(pattern)
	pathParts := splitPath(path)
	return matchParts(patternParts, pathParts)
}

// splitPattern 将 glob 模式按 / 分割。
func splitPattern(p string) []string {
	if p == "" {
		return nil
	}
	return strings.Split(filepath.ToSlash(p), "/")
}

// splitPath 将文件路径按 / 分割。
func splitPath(p string) []string {
	if p == "" {
		return nil
	}
	return strings.Split(filepath.ToSlash(p), "/")
}

// matchParts 递归匹配分段后的 pattern 与 path。
func matchParts(pat, path []string) bool {
	if len(pat) == 0 && len(path) == 0 {
		return true
	}
	if len(pat) == 0 {
		return false
	}

	// ** 的处理
	if pat[0] == "**" {
		// ** 匹配零层：跳过 **
		if matchParts(pat[1:], path) {
			return true
		}
		// ** 匹配一层或多层
		for i := 0; i < len(path); i++ {
			if matchParts(pat[1:], path[i:]) {
				return true
			}
		}
		return false
	}

	if len(path) == 0 {
		return false
	}

	// 普通段匹配
	matched, _ := filepath.Match(pat[0], path[0])
	if !matched {
		return false
	}

	return matchParts(pat[1:], path[1:])
}
