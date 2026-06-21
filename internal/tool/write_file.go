package tool

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// writeFileArgs 是 write_file 工具的参数结构。
type writeFileArgs struct {
	Path    string `json:"path"`    // 目标文件路径（必填）
	Content string `json:"content"` // 要写入的内容（必填）
}

// writeFileTool 实现文件写入工具。
type writeFileTool struct{}

func (t *writeFileTool) Name() string { return "write_file" }
func (t *writeFileTool) Description() string {
	return "将内容写入文件（覆盖）。父目录不存在时自动创建。"
}
func (t *writeFileTool) ReadOnly() bool { return false }

func (t *writeFileTool) Parameters() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"path": map[string]any{
				"type":        "string",
				"description": "目标文件路径",
			},
			"content": map[string]any{
				"type":        "string",
				"description": "要写入的文件内容",
			},
		},
		"required": []any{"path", "content"},
	}
}

func (t *writeFileTool) Execute(ctx context.Context, args json.RawMessage) Result {
	var a writeFileArgs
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

	// 创建父目录（如不存在）
	dir := filepath.Dir(a.Path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return Result{IsError: true, Content: fmt.Sprintf("创建父目录失败: %v", err)}
	}

	// 写入文件（覆盖）
	if err := os.WriteFile(a.Path, []byte(a.Content), 0o644); err != nil {
		return Result{IsError: true, Content: fmt.Sprintf("写入文件失败: %v", err)}
	}

	return Result{Content: fmt.Sprintf("已写入 %s（%d 字节）", a.Path, len(a.Content))}
}
