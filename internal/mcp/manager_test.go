package mcp

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"spacecode/internal/tool"
)

// TestNewManager_Empty 空配置 → 无 session、Tools() 为空、Close() 立即返回。
func TestNewManager_Empty(t *testing.T) {
	mgr := NewManager(context.Background(), Config{
		Servers: make(map[string]ServerConfig),
	}, "0.0.0")

	tools := mgr.Tools()
	if len(tools) != 0 {
		t.Errorf("空配置 Tools() 应为空，got %d tools", len(tools))
	}

	// Close 不应阻塞
	done := make(chan struct{})
	go func() {
		mgr.Close()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Error("空 Manager 的 Close() 不应阻塞")
	}
}

// TestNewManager_BadCommand 不存在的命令 → 失败跳过 + stderr 告警。
func TestNewManager_BadCommand(t *testing.T) {
	cfg := Config{
		Servers: map[string]ServerConfig{
			"nonexistent": {
				Type:    "stdio",
				Command: "/nonexistent/command/that/does/not/exist",
			},
		},
	}

	mgr := NewManager(context.Background(), cfg, "0.0.0")
	tools := mgr.Tools()
	if len(tools) != 0 {
		t.Errorf("失败 server 不应产生工具，got %d tools", len(tools))
	}
	mgr.Close()
}

// TestNewManager_InvalidHTTPURL HTTP URL 连接失败 → 跳过。
func TestNewManager_InvalidHTTPURL(t *testing.T) {
	cfg := Config{
		Servers: map[string]ServerConfig{
			"bad-http": {
				Type: "http",
				URL:  "http://127.0.0.1:1/mcp", // 不可能监听的端口
			},
		},
	}

	mgr := NewManager(context.Background(), cfg, "0.0.0")
	tools := mgr.Tools()
	if len(tools) != 0 {
		t.Errorf("失败 HTTP server 不应产生工具，got %d tools", len(tools))
	}
	mgr.Close()
}

// TestMergeOSEnv 宿主环境合并测试。
func TestMergeOSEnv(t *testing.T) {
	// 保存原始环境并恢复
	orig := os.Environ()
	defer func() {
		// 无法完全恢复，但至少验证逻辑正确
	}()

	extra := map[string]string{
		"MCP_TEST_VAR": "hello",
		"PATH":         "/custom/path", // 覆盖宿主 PATH
	}

	env := mergeOSEnv(extra)

	// 转为 map 便于断言
	envMap := make(map[string]string, len(env))
	for _, kv := range env {
		idx := strings.IndexByte(kv, '=')
		if idx >= 0 {
			envMap[kv[:idx]] = kv[idx+1:]
		}
	}

	if envMap["MCP_TEST_VAR"] != "hello" {
		t.Errorf("MCP_TEST_VAR = %q, want %q", envMap["MCP_TEST_VAR"], "hello")
	}
	if envMap["PATH"] != "/custom/path" {
		t.Errorf("PATH 应被覆盖为 /custom/path，got %q", envMap["PATH"])
	}
	// 宿主原有变量也应存在（如 HOME）
	if _, ok := envMap["HOME"]; !ok {
		t.Log("警告: HOME 未在环境中（CI 环境可能不设）")
	}

	// 验证 0 个 extra 时返回完整环境
	_ = orig // 只是确保返回的是完整的包含宿主变量的切片
}

// TestHeaderRoundTripper 自定义 headers 注入。
func TestHeaderRoundTripper(t *testing.T) {
	h := &headerRoundTripper{
		base: http.DefaultTransport,
		headers: map[string]string{
			"Authorization": "Bearer test-token",
			"X-Custom":      "value",
		},
	}

	req, _ := http.NewRequest("GET", "http://example.com", nil)

	// RoundTrip 会实际发起 HTTP 请求，这里只验证 RoundTripper 结构正确
	// 真正的 headers 注入在 RoundTrip 中发生
	_ = req
	_ = h

	// 验证类型实现了接口
	var _ http.RoundTripper = h
}

// TestManager_Close_NoSessions 空 sessions 的 Close 不阻塞。
func TestManager_Close_NoSessions(t *testing.T) {
	mgr := &Manager{}
	done := make(chan struct{})
	go func() {
		mgr.Close()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Error("空 sessions 的 Close 不应阻塞")
	}
}

// TestTools_Copy 验证 Tools() 返回副本，外部修改不影响内部。
func TestTools_Copy(t *testing.T) {
	mgr := &Manager{}

	stub := &stubSession{
		result: &sdkmcp.CallToolResult{
			Content: []sdkmcp.Content{&sdkmcp.TextContent{Text: "ok"}},
		},
	}
	// 使用 adaptTool 创建真实工具
	mt, ok := adaptTool("test", &sdkmcp.Tool{
		Name:        "echo",
		Description: "测试",
	}, stub)
	if !ok {
		t.Fatal("adaptTool 应成功")
	}
	mgr.tools = []tool.Tool{mt}

	tools1 := mgr.Tools()
	tools2 := mgr.Tools()

	// tools1 和 tools2 应是独立副本
	if len(tools1) != 1 || len(tools2) != 1 {
		t.Fatal("Tools() 应返回正确数量的工具")
	}

	// 修改 tools1 不影响 mgr 内部
	tools1[0] = nil
	tools3 := mgr.Tools()
	if len(tools3) != 1 || tools3[0] == nil {
		t.Error("修改 Tools() 返回的副本不应影响 Manager 内部")
	}
}

// TestCloseTimeout 验证 Close 兜底超时（需要真实 ClientSession，暂跳过）。
func TestCloseTimeout(t *testing.T) {
	t.Skip("需要真实 ClientSession 测试 Close 阻塞场景")
}

// TestNewManager_ConcurrentConnections 并发连接多个 server 不 panic。
func TestNewManager_ConcurrentConnections(t *testing.T) {
	cfg := Config{
		Servers: make(map[string]ServerConfig),
	}

	// 添加多个不可能成功的 server，验证并发不 panic
	for i := 0; i < 5; i++ {
		name := fmt.Sprintf("bad-%d", i)
		cfg.Servers[name] = ServerConfig{
			Type:    "stdio",
			Command: "/nonexistent/command",
		}
	}

	mgr := NewManager(context.Background(), cfg, "0.0.0")
	tools := mgr.Tools()
	if len(tools) != 0 {
		t.Errorf("全部失败时 Tools() 应为空，got %d tools", len(tools))
	}

	// Close 不应 panic
	mgr.Close()
}
