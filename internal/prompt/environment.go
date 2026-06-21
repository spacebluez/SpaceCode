package prompt

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

// Environment 承载运行环境信息，供模型感知当前上下文。
// 所有字段由 GatherEnvironment 填充，空值在 Render 中自动省略。
type Environment struct {
	WorkingDir string // os.Getwd() 结果；失败则留空
	Platform   string // runtime.GOOS
	Date       string // 当前日期，格式 2006-01-02
	GitStatus  string // git status --porcelain 输出摘要；非 git 目录/超时/失败则留空
	Version    string // 应用版本（由调用方传入）
	Model      string // 当前模型名（provider.Model()）
}

// GatherEnvironment 采集运行环境信息。git 采集有短超时保护，失败降级留空。
// version 与 model 由调用方提供（从 agent/banner 传入）。
func GatherEnvironment(version, model string) Environment {
	env := Environment{
		Platform: runtime.GOOS,
		Date:     time.Now().Format("2006-01-02"),
		Version:  version,
		Model:    model,
	}

	if wd, err := os.Getwd(); err == nil {
		env.WorkingDir = wd
	}

	// git 状态采集：短超时，不阻塞
	env.GitStatus = gatherGitStatus()

	return env
}

// gatherGitStatus 执行 git status --porcelain，2s 超时保护。
// 失败/非 git 目录/超时返回空字符串。
func gatherGitStatus() string {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, "git", "status", "--porcelain")
	var stdout bytes.Buffer
	cmd.Stdout = &stdout

	if err := cmd.Run(); err != nil {
		// 非 git 目录、git 不可用、超时等均降级为空
		return ""
	}

	output := strings.TrimSpace(stdout.String())
	if output == "" {
		return "" // 干净工作区：省略 git 状态行
	}

	// 取一个简短摘要：前 5 行
	lines := strings.Split(output, "\n")
	summary := fmt.Sprintf("%d 个文件有改动", len(lines))
	if len(lines) <= 5 {
		summary += ":\n" + output
	} else {
		summary += "，前 5 个:\n" + strings.Join(lines[:5], "\n")
	}
	return summary
}

// Render 将环境信息渲染为「环境信息」段文本。
// 空值字段自动省略，不产生空行。
func (e Environment) Render() string {
	var parts []string

	add := func(label, value string) {
		if value != "" {
			parts = append(parts, fmt.Sprintf("%s: %s", label, value))
		}
	}

	add("工作目录", e.WorkingDir)
	add("平台", e.Platform)
	add("日期", e.Date)
	if e.GitStatus != "" {
		parts = append(parts, "Git 状态: "+e.GitStatus)
	}
	add("版本", e.Version)
	add("模型", e.Model)

	return strings.Join(parts, "\n")
}
