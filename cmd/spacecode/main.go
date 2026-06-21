// SpaceCode —— 终端 AI 编程助手
// 多协议 LLM 终端对话客户端
package main

import (
	"context"
	"fmt"
	"os"

	"spacecode/internal/config"
	"spacecode/internal/mcp"
	"spacecode/internal/permission"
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

	// 加载 MCP server 配置并注册远端工具
	mcpCfg, _ := mcp.LoadConfig(cwd)
	mgr := mcp.NewManager(context.Background(), mcpCfg, version)
	defer mgr.Close()
	for _, t := range mgr.Tools() {
		reg.Register(t)
	}

	// 构造权限引擎（项目根即 cwd）
	eng, err := permission.NewEngine(cwd)
	if err != nil {
		// 权限引擎降级：仍可运行，但沙箱可能未完全解析
		fmt.Fprintln(os.Stderr, "权限引擎降级:", err)
	}

	// 启动 TUI（注入权限引擎）
	m := tui.New(cfg.Providers, version, cwd, reg, eng)
	if err := m.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "运行错误: %v\n", err)
		os.Exit(1)
	}
}
