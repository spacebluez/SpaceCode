package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"spacecode/internal/tool"
)

// CallToolTimeout MCP 工具调用超时（单测可临时改小）。
var CallToolTimeout = 30 * time.Second

// validNameRE 校验工具全名仅含 LLM 安全字符。
var validNameRE = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// nonTextWarnOnce 对每个 fullName 仅告警一次非 text 内容块。
var nonTextWarnOnce sync.Map

// callerSession 是 mcpTool 依赖的最小会话能力（生产实现是 *sdkmcp.ClientSession）。
type callerSession interface {
	CallTool(ctx context.Context, params *sdkmcp.CallToolParams) (*sdkmcp.CallToolResult, error)
}

// mcpTool 把远端 MCP 工具适配为 tool.Tool 接口。
type mcpTool struct {
	fullName   string         // "mcp__<server>__<tool>"
	remoteName string         // server 上的原始工具名
	descr      string         // 工具描述
	schema     map[string]any // JSON Schema 透传
	readOnly   bool           // 仅来自远端 annotations.readOnlyHint==true
	cs         callerSession  // 关联的 MCP 会话
}

// Name 实现 tool.Tool。
func (m *mcpTool) Name() string { return m.fullName }

// Description 实现 tool.Tool。
func (m *mcpTool) Description() string { return m.descr }

// Parameters 实现 tool.Tool。
func (m *mcpTool) Parameters() map[string]any { return m.schema }

// ReadOnly 实现 tool.Tool。
func (m *mcpTool) ReadOnly() bool { return m.readOnly }

// Execute 实现 tool.Tool：通过 MCP 会话调用远端工具，收集文本内容块。
func (m *mcpTool) Execute(ctx context.Context, args json.RawMessage) tool.Result {
	ctx2, cancel := context.WithTimeout(ctx, CallToolTimeout)
	defer cancel()

	// 解析参数：空 / 全空白 → nil map
	var argMap map[string]any
	if len(args) > 0 {
		trimmed := strings.TrimSpace(string(args))
		if trimmed != "" && trimmed != "{}" {
			if err := json.Unmarshal(args, &argMap); err != nil {
				return tool.Result{
					Content: "参数解析失败: " + err.Error(),
					IsError: true,
				}
			}
		}
	}

	res, err := m.cs.CallTool(ctx2, &sdkmcp.CallToolParams{
		Name:      m.remoteName,
		Arguments: argMap,
	})
	if err != nil {
		return tool.Result{
			Content: "MCP 工具调用失败: " + err.Error(),
			IsError: true,
		}
	}

	// 收集 text 内容块
	var sb strings.Builder
	nonTextCount := 0
	for i, block := range res.Content {
		if tc, ok := block.(*sdkmcp.TextContent); ok {
			if i > 0 && sb.Len() > 0 {
				sb.WriteString("\n")
			}
			sb.WriteString(tc.Text)
		} else {
			nonTextCount++
		}
	}

	// 非 text 块一次性告警
	if nonTextCount > 0 {
		if _, loaded := nonTextWarnOnce.LoadOrStore(m.fullName, struct{}{}); !loaded {
			fmt.Fprintf(os.Stderr, "[mcp] warn: tool %s returned %d non-text content block(s) (dropped)\n",
				m.fullName, nonTextCount)
		}
	}

	return tool.Result{
		Content: sb.String(),
		IsError: res.IsError,
	}
}

// adaptTool 把 SDK 返回的远端工具适配为 mcpTool。
// 返回 (nil, false) 表示该工具应被跳过（命名非法等）。
func adaptTool(serverName string, t *sdkmcp.Tool, cs callerSession) (*mcpTool, bool) {
	fullName := "mcp__" + serverName + "__" + t.Name

	// 校验工具名
	if !validNameRE.MatchString(fullName) {
		fmt.Fprintf(os.Stderr, "[mcp] warn: skip tool %s: name contains illegal characters\n", fullName)
		return nil, false
	}

	// 描述：空则兜底
	descr := t.Description
	if descr == "" {
		descr = "来自 MCP server " + serverName + " 的工具 " + t.Name
	}

	// 参数 schema：透传 JSON Schema，空则兜底
	var schema map[string]any
	if t.InputSchema != nil {
		b, _ := json.Marshal(t.InputSchema)
		_ = json.Unmarshal(b, &schema)
	}
	if len(schema) == 0 {
		schema = map[string]any{"type": "object"}
	}

	// readOnly：仅当 annotations.readOnlyHint == true
	readOnly := t.Annotations != nil && t.Annotations.ReadOnlyHint

	return &mcpTool{
		fullName:   fullName,
		remoteName: t.Name,
		descr:      descr,
		schema:     schema,
		readOnly:   readOnly,
		cs:         cs,
	}, true
}
