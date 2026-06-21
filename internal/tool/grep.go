package tool

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// grepArgs 是 grep 工具的参数结构。
type grepArgs struct {
	Pattern string `json:"pattern"` // 搜索的正则表达式（RE2），必填
	Path    string `json:"path"`    // 搜索起始目录，可选
	Glob    string `json:"glob"`    // 文件名过滤 glob，可选
}

// grepTool 实现代码内容搜索工具。
type grepTool struct{}

func (t *grepTool) Name() string { return "grep" }
func (t *grepTool) Description() string {
	return "在文件内容中搜索正则表达式匹配，返回 file:line:content 格式的命中列表。使用 RE2 正则语法。"
}
func (t *grepTool) ReadOnly() bool { return true }

func (t *grepTool) Parameters() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"pattern": map[string]any{
				"type":        "string",
				"description": "要搜索的正则表达式（RE2 语法）",
			},
			"path": map[string]any{
				"type":        "string",
				"description": "搜索起始目录，默认为当前工作目录",
			},
			"glob": map[string]any{
				"type":        "string",
				"description": "文件名过滤 glob 模式，如 *.go",
			},
		},
		"required": []any{"pattern"},
	}
}

func (t *grepTool) Execute(ctx context.Context, args json.RawMessage) Result {
	var a grepArgs
	if err := json.Unmarshal(args, &a); err != nil {
		return Result{IsError: true, Content: fmt.Sprintf("参数解析失败: %v", err)}
	}
	if a.Pattern == "" {
		return Result{IsError: true, Content: "pattern 参数不能为空"}
	}
	if a.Path == "" {
		a.Path = "."
	}

	// 编译正则
	re, err := regexp.Compile(a.Pattern)
	if err != nil {
		return Result{IsError: true, Content: fmt.Sprintf("正则表达式无效: %v", err)}
	}

	type match struct {
		file    string
		line    int
		content string
	}
	var matches []match
	maxResults := 100

	err = filepath.WalkDir(a.Path, func(path string, d fs.DirEntry, err error) error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		if err != nil {
			return nil
		}

		if d.IsDir() {
			if d.Name() == ".git" {
				return fs.SkipDir
			}
			return nil
		}

		// glob 过滤
		if a.Glob != "" {
			matched, _ := filepath.Match(a.Glob, d.Name())
			if !matched {
				return nil
			}
		}

		// 读取并搜索文件
		f, err := os.Open(path)
		if err != nil {
			return nil
		}
		defer f.Close()

		relPath, _ := filepath.Rel(a.Path, path)
		if relPath == "" {
			relPath = path
		}

		scanner := bufio.NewScanner(f)
		// 设置 scanner 缓冲区，以处理较长的行
		scanner.Buffer(make([]byte, 0, 64*1024), 1*1024*1024)
		lineNum := 0
		for scanner.Scan() {
			lineNum++
			if len(matches) >= maxResults {
				break
			}
			text := scanner.Text()
			if re.MatchString(text) {
				matches = append(matches, match{
					file:    relPath,
					line:    lineNum,
					content: text,
				})
			}
		}
		// 检查是否有超长行导致扫描器静默中止
		if err := scanner.Err(); err != nil {
			if len(matches) < maxResults {
				matches = append(matches, match{
					file:    relPath,
					line:    0,
					content: fmt.Sprintf("[搜索不完整: %v]", err),
				})
			}
		}

		return nil
	})

	if err != nil && ctx.Err() != nil {
		return Result{IsError: true, Content: "操作已取消"}
	}

	// 按文件和行号排序
	sort.Slice(matches, func(i, j int) bool {
		if matches[i].file != matches[j].file {
			return matches[i].file < matches[j].file
		}
		return matches[i].line < matches[j].line
	})

	if len(matches) == 0 {
		return Result{Content: "无命中"}
	}

	// 组装输出
	var lines []string
	for _, m := range matches {
		if m.line > 0 {
			lines = append(lines, fmt.Sprintf("%s:%d:%s", m.file, m.line, m.content))
		} else {
			lines = append(lines, fmt.Sprintf("%s: %s", m.file, m.content))
		}
	}

	if len(matches) >= maxResults {
		lines = append(lines, "[truncated: 仅显示前 100 条]")
	}

	return Result{Content: strings.Join(lines, "\n")}
}
