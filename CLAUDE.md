# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## 项目概述

SpaceCode 是一个终端 AI 编程助手（类似 Claude Code），使用 Go 1.26.4 实现。它通过 TUI 界面与用户交互，支持多协议 LLM 后端（Anthropic / OpenAI 兼容协议），具备完整的工具调用闭环能力。

## 语言与风格

- 用中文回答，代码注释使用中文
- 新增代码与已有代码保持风格一致（命名、注释密度、惯用写法）

## 构建与开发

```bash
# 构建
go build -o spacecode ./cmd/spacecode/

# 运行（需要 .spacecode/config.yaml 配置 API key）
./spacecode

# 运行全部测试（E2E 测试需要真实 API key，会失败是正常的）
go test ./...

# 只跑非 E2E 测试
go test $(go list ./... | grep -v agent) ./internal/agent/ -run '^Test[A-Z]' -short

# 跑单个包的测试
go test ./internal/tool/ -v

# 跑单个测试
go test ./internal/tool/ -run TestEditFile_Success -v

# 跑单个包的 race 检测
go test -race ./internal/conversation/
```

## 架构总览（自底向上）

### `internal/config` — 配置层
- 读取 `.spacecode/config.yaml`，解析为 `ProviderConfig` 列表
- 每个 provider 含 `name`、`protocol`（"anthropic"|"openai"）、`base_url`、`api_key`、`model`、`thinking`
- 配置文件路径硬编码为 `.spacecode/config.yaml`（相对于启动时 CWD）
- ⚠️ `.spacecode/config.yaml` 含 API 密钥，已在 `.gitignore` 中排除

### `internal/llm` — LLM 抽象层
- 核心接口 `Provider`：`Name()` / `Model()` / `Stream(ctx, messages, tools) -> <-chan StreamEvent`
- `StreamEvent` 四态语义：Text 增量 / ToolCalls / Done / Err
- 两个适配器：`anthropicProvider`（anthropic-sdk-go）和 `openaiProvider`（openai-go/v3）
- 适配器负责：注入 system prompt、协议转换、流事件迭代、思考增量丢弃
- 工具结果回灌时，Anthropic 协议将 tool_result 放入 user 消息，OpenAI 放入独立 tool 消息
- 工厂函数 `llm.New(cfg)` 按 protocol 字段选择适配器

### `internal/tool` — 工具层（零外部依赖，不感知 LLM 协议）
- 统一接口 `Tool`：`Name()` / `Description()` / `Parameters()`（返回 JSON Schema map）/ `Execute(ctx, args) Result`
- `Result` 永远以值类型返回，`IsError=true` 表示结构化错误（非 Go error）
- `Registry`：按名注册、导出 `[]ToolDefinition`、按名执行（含 30s 超时）
- 6 个内置工具：`read_file`（cat -n 风格）、`write_file`（覆盖+mk parent）、`edit_file`（唯一匹配替换）、`bash`（sh/cmd 执行）、`glob`（支持 ** 递归）、`grep`（RE2 正则，file:line:content 输出）
- 各工具独立实现 `truncate` 截断（行数 + 字符数）

### `internal/conversation` — 对话历史
- 进程内维护 `[]llm.Message`，不持久化
- 支持 user / assistant（含 ToolCalls）/ tool（含 ToolResults）三种角色
- `Messages()` 返回独立副本，外部修改不影响内部

### `internal/agent` — 单轮闭环编排（核心）
- **请求#1**：带工具定义发送消息 → **收集工具调用** → **顺序执行** → **回灌结果** → **请求#2**：续答 → 停
- 单轮上限：请求#2 仍返回工具调用则忽略，不递归执行
- 通过 channel 发出 `Event` 流（Text / Tool / Done / Err），TUI 消费
- `argsPreview` 从 JSON 参数提取前 2 个键值对用于 UI 展示
- 测试用 fakeProvider 按预置脚本模拟 LLM 行为，无需真实 API

### `internal/prompt` — System Prompt 与 Banner
- 内置 `SystemPrompt` 常量，每次对话请求注入
- `CatBanner` ASCII 猫图案，`RenderBanner` 组装启动横幅

### `internal/tui` — Bubble Tea TUI 层
- 三态状态机：`stateSelecting`（多 provider 选择）→ `stateIdle`（等待输入）→ `stateStreaming`（流式回复）
- 采用 scrollback 模型（非 AltScreen），历史对话保留在终端滚动缓冲区
- textarea 单行输入，spinner + 计时显示进行中状态
- 工具调用以 `● name(args)` 格式渲染，结果以 `⎿ result` 缩进展示
- `/exit` 或 Ctrl+C 退出，Ctrl+C 也能取消进行中的请求
- glamour 渲染 Markdown 回复
- 底部状态栏：左侧 provider 名，右侧 model 名

### `cmd/spacecode/main.go` — 入口
- 顺序：`config.Load()` → `tool.NewDefaultRegistry()` → `tui.New()` → `m.Run()`

## 配置格式

```yaml
# .spacecode/config.yaml（含 API 密钥，勿提交）
providers:
  - name: DeepSeek
    protocol: openai          # "anthropic" | "openai"
    api_key: "sk-xxx"
    model: deepseek-chat
    base_url: "https://api.deepseek.com/v1"
    # thinking: true          # 仅 anthropic 生效，启用扩展思考
```

支持多 provider，启动时若配置了多个 provider 会先让用户选择。

## 测试策略

- **单元测试**：`internal/config`、`internal/conversation`、`internal/tool`、`internal/prompt`、`internal/agent` 均有单元测试
- **E2E 测试**：位于 `internal/agent/e2e_test.go`，需真实 API key，`go test ./...` 会失败
- 新增工具必须配套单元测试（参考 `tool_test.go`）
- Agent 测试用 fakeProvider + echoTool 模拟闭环，无需 API 调用

## 开发注意事项

- 添加新工具：实现 `tool.Tool` 接口 → 在 `NewDefaultRegistry()` 中注册 → 写测试
- 协议适配器改动需同时验证两个 provider 的行为一致性
- TUI 改动后需在真实终端中测试（特别是 Windows 兼容性——游标块状、深色主题）
- `streamOnce` 中请求#2 忽略工具调用（单轮上限），不要在请求#2 后递归回灌
- Anthropic thinking 仅在首轮请求启用，续答不启用（避免 thinking signature 问题）
