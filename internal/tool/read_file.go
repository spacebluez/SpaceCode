package tool

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
)

// readFileArgs 是 read_file 工具的参数结构。
type readFileArgs struct {
	Path string `json:"path"` // 要读取的文件路径（必填）
}

// readFileTool 实现文件读取工具。
type readFileTool struct{}

func (t *readFileTool) Name() string { return "read_file" }
func (t *readFileTool) Description() string {
	return "读取指定文件的文本内容，返回带行号的内容。文件不存在或不可读时返回结构化错误。"
}
func (t *readFileTool) ReadOnly() bool { return true }

func (t *readFileTool) Parameters() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"path": map[string]any{
				"type":        "string",
				"description": "要读取的文件路径",
			},
		},
		"required": []any{"path"},
	}
}

func (t *readFileTool) Execute(ctx context.Context, args json.RawMessage) Result {
	var a readFileArgs
	if err := json.Unmarshal(args, &a); err != nil {
		return Result{IsError: true, Content: fmt.Sprintf("参数解析失败: %v", err)}
	}
	if a.Path == "" {
		return Result{IsError: true, Content: "path 参数不能为空"}
	}

	// 检查 ctx 是否已取消
	select {
	case <-ctx.Done():
		return Result{IsError: true, Content: "操作已取消"}
	default:
	}

	// 获取文件信息以判断是否为目录
	info, err := os.Stat(a.Path)
	if err != nil {
		if os.IsNotExist(err) {
			return Result{IsError: true, Content: fmt.Sprintf("文件不存在: %s", a.Path)}
		}
		return Result{IsError: true, Content: fmt.Sprintf("无法读取文件: %v", err)}
	}
	if info.IsDir() {
		return Result{IsError: true, Content: fmt.Sprintf("路径是目录而非文件: %s", a.Path)}
	}

	// 读取文件
	data, err := os.ReadFile(a.Path)
	if err != nil {
		return Result{IsError: true, Content: fmt.Sprintf("读取文件失败: %v", err)}
	}

	// 按行加行号（cat -n 风格）
	text := string(data)
	lines := splitLines(text)
	var result string
	for i, line := range lines {
		result += fmt.Sprintf("%6d\t%s\n", i+1, line)
	}

	// 截断：≤2000 行 / ≤256KB
	result = truncate(result, 2000, 256*1024)
	return Result{Content: result}
}

// splitLines 按换行符分割文本，保留空行。
func splitLines(s string) []string {
	if s == "" {
		return []string{""}
	}
	lines := make([]string, 0)
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			lines = append(lines, s[start:i])
			start = i + 1
		}
	}
	if start <= len(s) {
		lines = append(lines, s[start:])
	}
	// 去除末尾空行（以 \n 结尾时 split 的惯例）
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}
