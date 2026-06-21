// SpaceCode —— 终端 AI 编程助手
// 多协议 LLM 终端对话客户端
package main

import (
	"fmt"
	"os"

	"spacecode/internal/config"
	"spacecode/internal/tool"
	"spacecode/internal/tui"
)

const version = "0.1.0"

func main() {
	// 获取当前工作目录
	cwd, err := os.Getwd()
	if err != nil {
		cwd = "."
	}

	// 加载配置
	cfg, err := config.Load(".spacecode/config.yaml")
	if err != nil {
		fmt.Fprintf(os.Stderr, "配置错误: %v\n", err)
		os.Exit(1)
	}

	// 构造工具注册中心
	reg := tool.NewDefaultRegistry()

	// 启动 TUI
	m := tui.New(cfg.Providers, version, cwd, reg)
	if err := m.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "运行错误: %v\n", err)
		os.Exit(1)
	}
}
