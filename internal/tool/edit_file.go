package tool

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

// editFileArgs 是 edit_file 工具的参数结构。
type editFileArgs struct {
	Path      string `json:"path"`       // 目标文件路径（必填）
	OldString string `json:"old_string"` // 要替换的原文片段（必填，需在文件中唯一匹配）
	NewString string `json:"new_string"` // 替换后的新文本（必填）
}

// editFileTool 实现文件编辑工具（唯一匹配替换）。
type editFileTool struct{}

func (t *editFileTool) Name() string { return "edit_file" }
func (t *editFileTool) Description() string {
	return "在文件中做唯一匹配替换。old_string 必须在文件中恰好出现一次，否则返回错误说明匹配次数。编辑前请先用 read_file 读取目标文件，确认 old_string 在当前文件内容中唯一。"
}
func (t *editFileTool) ReadOnly() bool { return false }

func (t *editFileTool) Parameters() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"path": map[string]any{
				"type":        "string",
				"description": "要编辑的文件路径",
			},
			"old_string": map[string]any{
				"type":        "string",
				"description": "要替换的原文片段，需在文件中唯一匹配",
			},
			"new_string": map[string]any{
				"type":        "string",
				"description": "替换后的新文本",
			},
		},
		"required": []any{"path", "old_string", "new_string"},
	}
}

func (t *editFileTool) Execute(ctx context.Context, args json.RawMessage) Result {
	var a editFileArgs
	if err := json.Unmarshal(args, &a); err != nil {
		return Result{IsError: true, Content: fmt.Sprintf("参数解析失败: %v", err)}
	}
	if a.Path == "" {
		return Result{IsError: true, Content: "path 参数不能为空"}
	}

	select {
	case <-ctx.Done():
		return Result{IsError: true, Content: "操作已取消"}
	default:
	}

	// 读取文件
	data, err := os.ReadFile(a.Path)
	if err != nil {
		return Result{IsError: true, Content: fmt.Sprintf("读取文件失败: %v", err)}
	}

	content := string(data)
	n := strings.Count(content, a.OldString)

	switch {
	case n == 0:
		return Result{IsError: true, Content: "未找到匹配的内容"}
	case n > 1:
		return Result{IsError: true, Content: fmt.Sprintf("匹配到 %d 处，old_string 不唯一，请提供更长上下文使其唯一", n)}
	default: // n == 1
		newContent := strings.Replace(content, a.OldString, a.NewString, 1)
		if err := os.WriteFile(a.Path, []byte(newContent), 0o644); err != nil {
			return Result{IsError: true, Content: fmt.Sprintf("写入文件失败: %v", err)}
		}
		return Result{Content: fmt.Sprintf("已替换文件 %s 中的 1 处匹配", a.Path)}
	}
}
