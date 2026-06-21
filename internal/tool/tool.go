// Package tool 提供统一的工具抽象、执行与注册中心。
// 零外部依赖，不感知 LLM 协议。
package tool

import (
	"context"
	"encoding/json"
	"strings"
)

// Result 工具执行结果——永远以值类型返回，从不返回 Go error。
type Result struct {
	Content string // 回灌给模型的文本（已截断/带行号等）
	IsError bool   // true 表示结构化错误，Content 即错误描述
}

// Tool 统一工具抽象。
// 每个工具暴露名称、描述、参数 Schema 和执行入口。
type Tool interface {
	Name() string               // 模型看到的工具名，如 "read_file"
	Description() string        // 给模型的用途说明
	Parameters() map[string]any // 手写 JSON Schema（type/properties/required）
	ReadOnly() bool             // true=只读工具（可并发执行 & Plan Mode 放行）
	Execute(ctx context.Context, args json.RawMessage) Result
}

// truncate 按行数和字符数截断文本。
// maxLines 或 maxChars 为 0 表示该维度不限制。
// 超出限制时尾部追加 "[truncated]" 标注。
func truncate(s string, maxLines, maxChars int) string {
	// 先按行截断
	if maxLines > 0 {
		lines := strings.Split(s, "\n")
		if len(lines) > maxLines {
			lines = lines[:maxLines]
			s = strings.Join(lines, "\n") + "\n[truncated]"
		}
	}

	// 再按字符截断
	if maxChars > 0 && len(s) > maxChars {
		// 在 maxChars 处截断，但尽量保留完整 UTF-8 字符
		cut := s[:maxChars]
		// 去除截断处可能产生的不完整 UTF-8 尾字节
		for len(cut) > 0 && cut[len(cut)-1]&0xC0 == 0x80 {
			cut = cut[:len(cut)-1]
		}
		if len(cut) > 0 {
			cut = cut[:len(cut)-1] // 去掉可能的不完整前导字节
		}
		s = cut + "\n[truncated]"
	}

	return s
}
