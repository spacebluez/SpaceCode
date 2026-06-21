package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"spacecode/internal/tool"
)

// stubSession 实现 callerSession 用于单测。
type stubSession struct {
	result *sdkmcp.CallToolResult
	err    error
}

func (s *stubSession) CallTool(_ context.Context, _ *sdkmcp.CallToolParams) (*sdkmcp.CallToolResult, error) {
	return s.result, s.err
}

// TestAdaptTool_NameFormat 命名拼接与非法字符跳过。
func TestAdaptTool_NameFormat(t *testing.T) {
	// 合法名
	toolDef := &sdkmcp.Tool{
		Name:        "search",
		Description: "搜索代码",
		InputSchema: map[string]any{"type": "object"},
	}
	mt, ok := adaptTool("github", toolDef, nil)
	if !ok {
		t.Fatal("合法工具名应通过")
	}
	if mt.fullName != "mcp__github__search" {
		t.Errorf("fullName = %q, want %q", mt.fullName, "mcp__github__search")
	}
	if mt.Name() != mt.fullName {
		t.Error("Name() 应返回 fullName")
	}

	// 非法字符
	badTool := &sdkmcp.Tool{
		Name:        "bad.name",
		Description: "bad",
	}
	_, ok = adaptTool("github", badTool, nil)
	if ok {
		t.Error("含 '.' 的工具名应被跳过")
	}

	// 含 @
	badTool2 := &sdkmcp.Tool{Name: "tool@version"}
	_, ok = adaptTool("s", badTool2, nil)
	if ok {
		t.Error("含 '@' 的工具名应被跳过")
	}
}

// TestAdaptTool_Description 空描述兜底。
func TestAdaptTool_Description(t *testing.T) {
	// 空描述
	toolDef := &sdkmcp.Tool{
		Name: "echo",
	}
	mt, ok := adaptTool("demo", toolDef, nil)
	if !ok {
		t.Fatal("adaptTool 应成功")
	}
	if mt.descr == "" {
		t.Error("空描述应有兜底文案")
	}
	if !strings.Contains(mt.descr, "demo") {
		t.Errorf("兜底描述应含 server 名，got %q", mt.descr)
	}

	// 有描述
	toolDef2 := &sdkmcp.Tool{
		Name:        "echo",
		Description: "重复输入",
	}
	mt2, ok := adaptTool("demo", toolDef2, nil)
	if !ok {
		t.Fatal("adaptTool 应成功")
	}
	if mt2.descr != "重复输入" {
		t.Errorf("描述应保留，got %q", mt2.descr)
	}
}

// TestAdaptTool_ReadOnly 只读标志适配。
func TestAdaptTool_ReadOnly(t *testing.T) {
	// Annotations 为 nil → readOnly = false
	toolDef := &sdkmcp.Tool{Name: "get", Annotations: nil}
	mt, _ := adaptTool("s", toolDef, nil)
	if mt.ReadOnly() {
		t.Error("Annotations==nil 时 readOnly 应为 false")
	}

	// ReadOnlyHint = false
	toolDef2 := &sdkmcp.Tool{
		Name:        "set",
		Annotations: &sdkmcp.ToolAnnotations{ReadOnlyHint: false},
	}
	mt2, _ := adaptTool("s", toolDef2, nil)
	if mt2.ReadOnly() {
		t.Error("ReadOnlyHint=false 时 readOnly 应为 false")
	}

	// ReadOnlyHint = true
	toolDef3 := &sdkmcp.Tool{
		Name:        "get",
		Annotations: &sdkmcp.ToolAnnotations{ReadOnlyHint: true},
	}
	mt3, _ := adaptTool("s", toolDef3, nil)
	if !mt3.ReadOnly() {
		t.Error("ReadOnlyHint=true 时 readOnly 应为 true")
	}
}

// TestAdaptTool_Schema 空 schema 兜底。
func TestAdaptTool_Schema(t *testing.T) {
	// InputSchema 为 nil
	toolDef := &sdkmcp.Tool{Name: "foo"}
	mt, _ := adaptTool("s", toolDef, nil)
	s := mt.Parameters()
	if s["type"] != "object" {
		t.Errorf("nil schema 兜底应含 type:object, got %v", s)
	}

	// InputSchema 为空 map
	toolDef2 := &sdkmcp.Tool{
		Name:        "foo",
		InputSchema: map[string]any{},
	}
	mt2, _ := adaptTool("s", toolDef2, nil)
	s2 := mt2.Parameters()
	if s2["type"] != "object" {
		t.Errorf("空 schema 兜底应含 type:object, got %v", s2)
	}
}

// TestMCPTool_Execute_Success 成功调用 + text 拼接。
func TestMCPTool_Execute_Success(t *testing.T) {
	stub := &stubSession{
		result: &sdkmcp.CallToolResult{
			Content: []sdkmcp.Content{
				&sdkmcp.TextContent{Text: "第一段"},
				&sdkmcp.TextContent{Text: "第二段"},
			},
			IsError: false,
		},
	}

	mt := &mcpTool{
		fullName:   "mcp__demo__echo",
		remoteName: "echo",
		descr:      "测试工具",
		schema:     map[string]any{"type": "object"},
		cs:         stub,
	}

	args := json.RawMessage(`{"message":"hello"}`)
	result := mt.Execute(context.Background(), args)

	if result.IsError {
		t.Errorf("成功调用不应报错，got: %s", result.Content)
	}
	if !strings.Contains(result.Content, "第一段") || !strings.Contains(result.Content, "第二段") {
		t.Errorf("结果应包含两段 text，got: %s", result.Content)
	}
}

// TestMCPTool_Execute_RemoteError 远端 IsError 映射。
func TestMCPTool_Execute_RemoteError(t *testing.T) {
	stub := &stubSession{
		result: &sdkmcp.CallToolResult{
			Content: []sdkmcp.Content{
				&sdkmcp.TextContent{Text: "something went wrong"},
			},
			IsError: true,
		},
	}

	mt := &mcpTool{
		fullName:   "mcp__demo__fail",
		remoteName: "fail",
		descr:      "会失败",
		schema:     map[string]any{"type": "object"},
		cs:         stub,
	}

	result := mt.Execute(context.Background(), json.RawMessage(`{}`))
	if !result.IsError {
		t.Error("远端 IsError 应映射为 IsError=true")
	}
	if result.Content != "something went wrong" {
		t.Errorf("Content = %q, want %q", result.Content, "something went wrong")
	}
}

// TestMCPTool_Execute_CallError 协议错误（连接断/超时等）转 IsError。
func TestMCPTool_Execute_CallError(t *testing.T) {
	stub := &stubSession{err: errors.New("connection reset")}
	mt := &mcpTool{
		fullName:   "mcp__demo__broken",
		remoteName: "broken",
		descr:      "坏的",
		schema:     map[string]any{"type": "object"},
		cs:         stub,
	}

	result := mt.Execute(context.Background(), json.RawMessage(`{}`))
	if !result.IsError {
		t.Error("CallTool 返回 error 时应映射为 IsError=true")
	}
	if !strings.Contains(result.Content, "connection reset") {
		t.Errorf("错误信息应包含原始 err，got: %s", result.Content)
	}
}

// TestMCPTool_Execute_Timeout 超时转 IsError。
func TestMCPTool_Execute_Timeout(t *testing.T) {
	// 保存原始超时并恢复
	orig := CallToolTimeout
	CallToolTimeout = 10 * 1 // 几乎立即超时
	defer func() { CallToolTimeout = orig }()

	stub := &stubSession{err: context.DeadlineExceeded}
	mt := &mcpTool{
		fullName:   "mcp__demo__slow",
		remoteName: "slow",
		descr:      "慢",
		schema:     map[string]any{"type": "object"},
		cs:         stub,
	}

	result := mt.Execute(context.Background(), json.RawMessage(`{}`))
	if !result.IsError {
		t.Error("超时时应返回 IsError=true")
	}
}

// TestMCPTool_Execute_InvalidJSON args 解析失败。
func TestMCPTool_Execute_InvalidJSON(t *testing.T) {
	mt := &mcpTool{
		fullName:   "mcp__demo__echo",
		remoteName: "echo",
		cs:         nil, // 不应被调用
	}

	result := mt.Execute(context.Background(), json.RawMessage(`{invalid}`))
	if !result.IsError {
		t.Error("非法 JSON 参数应返回 IsError=true")
	}
	if !strings.Contains(result.Content, "参数解析失败") {
		t.Errorf("错误信息应提示参数解析失败，got: %s", result.Content)
	}
}

// TestMCPTool_Interface 验证 mcpTool 实现 tool.Tool 接口。
func TestMCPTool_Interface(t *testing.T) {
	mt := &mcpTool{
		fullName:   "mcp__test__tool",
		remoteName: "tool",
		descr:      "测试",
		schema:     map[string]any{"type": "object", "properties": map[string]any{"x": map[string]any{"type": "string"}}},
		readOnly:   true,
	}

	var _ tool.Tool = mt // 编译期断言

	if mt.Name() != "mcp__test__tool" {
		t.Errorf("Name = %q", mt.Name())
	}
	if mt.Description() != "测试" {
		t.Errorf("Description = %q", mt.Description())
	}
	if !mt.ReadOnly() {
		t.Error("ReadOnly 应为 true")
	}
	params := mt.Parameters()
	if params["type"] != "object" {
		t.Error("Parameters 应包含 type:object")
	}
}

// TestMCPTool_Execute_EmptyArgs 空参数处理。
func TestMCPTool_Execute_EmptyArgs(t *testing.T) {
	stub := &stubSession{
		result: &sdkmcp.CallToolResult{
			Content: []sdkmcp.Content{&sdkmcp.TextContent{Text: "ok"}},
		},
	}

	mt := &mcpTool{
		fullName:   "mcp__demo__echo",
		remoteName: "echo",
		descr:      "测试",
		schema:     map[string]any{"type": "object"},
		cs:         stub,
	}

	// 空参数
	result := mt.Execute(context.Background(), json.RawMessage(``))
	if result.IsError {
		t.Errorf("空参数应正常执行，got error: %s", result.Content)
	}

	// "{}" 参数
	result = mt.Execute(context.Background(), json.RawMessage(`{}`))
	if result.IsError {
		t.Errorf("{} 参数应正常执行，got error: %s", result.Content)
	}
}
