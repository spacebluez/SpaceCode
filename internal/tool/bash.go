package tool

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"runtime"
	"strings"
)

// bashArgs 是 bash 工具的参数结构。
type bashArgs struct {
	Command string `json:"command"` // 要执行的 shell 命令（必填）
}

// bashTool 实现命令执行工具。
type bashTool struct{}

func (t *bashTool) Name() string { return "bash" }
func (t *bashTool) Description() string {
	return "执行 shell 命令，返回标准输出、标准错误和退出码。受超时约束。读文件、找文件、搜内容请优先用 read_file/glob/grep，不要用 bash 拼凑。"
}
func (t *bashTool) ReadOnly() bool { return false }

func (t *bashTool) Parameters() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"command": map[string]any{
				"type":        "string",
				"description": "要执行的 shell 命令",
			},
		},
		"required": []any{"command"},
	}
}

func (t *bashTool) Execute(ctx context.Context, args json.RawMessage) Result {
	var a bashArgs
	if err := json.Unmarshal(args, &a); err != nil {
		return Result{IsError: true, Content: fmt.Sprintf("参数解析失败: %v", err)}
	}
	if a.Command == "" {
		return Result{IsError: true, Content: "command 参数不能为空"}
	}

	// 按平台选 shell
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(ctx, "cmd", "/C", a.Command)
	} else {
		cmd = exec.CommandContext(ctx, "sh", "-c", a.Command)
	}

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()

	// 检查是否超时/取消
	if ctx.Err() == context.DeadlineExceeded {
		return Result{IsError: true, Content: "命令超时"}
	}
	if ctx.Err() != nil {
		return Result{IsError: true, Content: "操作已取消"}
	}

	exitCode := 0
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			exitCode = exitErr.ExitCode()
		} else {
			return Result{IsError: true, Content: fmt.Sprintf("命令执行失败: %v", err)}
		}
	}

	// 组装输出
	var parts []string
	if stdout.Len() > 0 {
		parts = append(parts, stdout.String())
	}
	if stderr.Len() > 0 {
		parts = append(parts, "[stderr]\n"+stderr.String())
	}
	parts = append(parts, fmt.Sprintf("[exit_code: %d]", exitCode))

	result := truncate(strings.Join(parts, "\n"), 0, 30000)

	// 非零退出不设 IsError，让模型根据结果判断
	return Result{Content: result}
}
