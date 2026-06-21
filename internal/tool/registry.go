package tool

import (
	"context"
	"encoding/json"
	"time"

	"spacecode/internal/llm"
)

// DefaultTimeout 单个工具执行的默认超时。
const DefaultTimeout = 30 * time.Second

// Registry 集中登记工具、按名查找、导出定义、按名执行。
type Registry struct {
	order []string        // 保持注册顺序，导出稳定
	tools map[string]Tool // 工具名 → 工具实例
}

// NewRegistry 创建一个空的注册中心。
func NewRegistry() *Registry {
	return &Registry{
		tools: make(map[string]Tool),
	}
}

// Register 注册一个工具。同名工具后注册的覆盖前者。
func (r *Registry) Register(t Tool) {
	if _, exists := r.tools[t.Name()]; !exists {
		r.order = append(r.order, t.Name())
	}
	r.tools[t.Name()] = t
}

// Get 按名查找工具。返回 false 表示未注册。
func (r *Registry) Get(name string) (Tool, bool) {
	t, ok := r.tools[name]
	return t, ok
}

// Definitions 按注册顺序导出全部工具定义，供注入 LLM 请求。
func (r *Registry) Definitions() []llm.ToolDefinition {
	defs := make([]llm.ToolDefinition, 0, len(r.order))
	for _, name := range r.order {
		t := r.tools[name]
		defs = append(defs, llm.ToolDefinition{
			Name:        t.Name(),
			Description: t.Description(),
			InputSchema: t.Parameters(),
		})
	}
	return defs
}

// ReadOnlyDefinitions 按注册顺序导出只读工具定义，供 Plan Mode 注入 LLM 请求。
func (r *Registry) ReadOnlyDefinitions() []llm.ToolDefinition {
	defs := make([]llm.ToolDefinition, 0, len(r.order))
	for _, name := range r.order {
		t := r.tools[name]
		if t.ReadOnly() {
			defs = append(defs, llm.ToolDefinition{
				Name:        t.Name(),
				Description: t.Description(),
				InputSchema: t.Parameters(),
			})
		}
	}
	return defs
}

// IsReadOnly 判定工具是否只读。未知工具返回 false（按串行处理）。
func (r *Registry) IsReadOnly(name string) bool {
	t, ok := r.Get(name)
	return ok && t.ReadOnly()
}

// NewDefaultRegistry 构造并注册 6 个默认工具：read_file、write_file、edit_file、bash、glob、grep。
func NewDefaultRegistry() *Registry {
	r := NewRegistry()
	r.Register(&readFileTool{})
	r.Register(&writeFileTool{})
	r.Register(&editFileTool{})
	r.Register(&bashTool{})
	r.Register(&globTool{})
	r.Register(&grepTool{})
	return r
}

// Execute 按名查找并执行工具。未命中返回 IsError 结果。
// 空 args（如 OpenAI 可能给空串而非 {}）按 {} 处理，避免误报参数错误。
func (r *Registry) Execute(ctx context.Context, name string, args json.RawMessage) Result {
	t, ok := r.Get(name)
	if !ok {
		return Result{IsError: true, Content: "未知工具: " + name}
	}
	if len(args) == 0 || string(args) == "" {
		args = json.RawMessage("{}")
	}
	return t.Execute(ctx, args)
}
