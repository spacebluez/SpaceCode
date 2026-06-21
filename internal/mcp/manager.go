package mcp

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"sort"
	"sync"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"spacecode/internal/tool"
)

// ConnectTimeout 每个 server 的连接 + 握手 + 列工具超时（单测可临时改小）。
var ConnectTimeout = 30 * time.Second

// CloseTimeout 退出时所有 session 关闭的总超时兜底（单测可临时改小）。
var CloseTimeout = 5 * time.Second

// Manager 管理所有 MCP server 的会话与工具。
type Manager struct {
	mu       sync.Mutex
	sessions []*session
	tools    []tool.Tool
}

// session 是一个已建立连接的 MCP server 会话。
type session struct {
	name string
	cs   *sdkmcp.ClientSession
}

// NewManager 并发连接所有 server，每个 server 30s 超时，失败仅跳过 + 告警。
// 阻塞直到所有 server 的尝试结束（成功 / 失败 / 超时）。
func NewManager(ctx context.Context, cfg Config, version string) *Manager {
	mgr := &Manager{}

	var wg sync.WaitGroup
	type adapted struct {
		t []tool.Tool
		s *session
	}

	results := make(chan adapted, len(cfg.Servers))

	for name, srv := range cfg.Servers {
		wg.Add(1)
		go func(name string, srv ServerConfig) {
			defer wg.Done()

			ctx2, cancel := context.WithTimeout(ctx, ConnectTimeout)
			defer cancel()

			// 构造 transport
			var transport sdkmcp.Transport
			switch srv.Type {
			case "stdio":
				cmd := exec.CommandContext(ctx2, srv.Command, srv.Args...)
				cmd.Env = mergeOSEnv(srv.Env)
				cmd.Stderr = os.Stderr
				transport = &sdkmcp.CommandTransport{Command: cmd}
			case "http":
				hc := &http.Client{
					Transport: &headerRoundTripper{
						base:    http.DefaultTransport,
						headers: srv.Headers,
					},
				}
				transport = &sdkmcp.StreamableClientTransport{
					Endpoint:             srv.URL,
					HTTPClient:           hc,
					DisableStandaloneSSE: true,
				}
			default:
				// validateServer 已过滤，不应到达此处
				return
			}

			client := sdkmcp.NewClient(&sdkmcp.Implementation{
				Name:    "spacecode",
				Version: version,
			}, nil)

			cs, err := client.Connect(ctx2, transport, nil)
			if err != nil {
				fmt.Fprintf(os.Stderr, "[mcp] warn: connect server %s failed: %v\n", name, err)
				return
			}

			lst, err := cs.ListTools(ctx2, nil)
			if err != nil {
				fmt.Fprintf(os.Stderr, "[mcp] warn: list tools for server %s failed: %v\n", name, err)
				cs.Close()
				return
			}

			// 适配工具
			var tools []tool.Tool
			for _, t := range lst.Tools {
				mt, ok := adaptTool(name, t, cs)
				if ok {
					tools = append(tools, mt)
				}
			}

			if len(tools) > 0 {
				results <- adapted{
					t: tools,
					s: &session{name: name, cs: cs},
				}
			} else {
				// 无有效工具，关闭会话
				cs.Close()
			}
		}(name, srv)
	}

	// 等所有 goroutine 结束，然后收集结果
	go func() {
		wg.Wait()
		close(results)
	}()

	for r := range results {
		mgr.mu.Lock()
		mgr.sessions = append(mgr.sessions, r.s)
		mgr.tools = append(mgr.tools, r.t...)
		mgr.mu.Unlock()
	}

	// 稳定排序：按 fullName（已含 server 前缀）
	sort.Slice(mgr.tools, func(i, j int) bool {
		return mgr.tools[i].Name() < mgr.tools[j].Name()
	})

	return mgr
}

// Tools 返回适配好的工具列表（稳定排序）。
func (m *Manager) Tools() []tool.Tool {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := make([]tool.Tool, len(m.tools))
	copy(cp, m.tools)
	return cp
}

// Close 关闭所有会话。每 session.Close 并发执行，总超时 5s 兜底，绝不阻塞退出。
func (m *Manager) Close() {
	m.mu.Lock()
	sessions := make([]*session, len(m.sessions))
	copy(sessions, m.sessions)
	m.mu.Unlock()

	if len(sessions) == 0 {
		return
	}

	var wg sync.WaitGroup
	for _, s := range sessions {
		wg.Add(1)
		go func(s *session) {
			defer wg.Done()
			s.cs.Close()
		}(s)
	}

	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(CloseTimeout):
	}
}

// headerRoundTripper 把自定义 headers 注入每个 HTTP 请求。
type headerRoundTripper struct {
	base    http.RoundTripper
	headers map[string]string
}

// RoundTrip 实现 http.RoundTripper。
func (h *headerRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	for k, v := range h.headers {
		req.Header.Set(k, v)
	}
	return h.base.RoundTrip(req)
}

// mergeOSEnv 将宿主环境变量与 extra 合并，同名宿主变量被 extra 覆盖。
// 返回 KEY=VAL 切片，供 cmd.Env 使用。
func mergeOSEnv(extra map[string]string) []string {
	envMap := make(map[string]string, len(extra))
	for _, kv := range os.Environ() {
		if idx := indexByte(kv, '='); idx >= 0 {
			envMap[kv[:idx]] = kv[idx+1:]
		}
	}
	for k, v := range extra {
		envMap[k] = v
	}

	result := make([]string, 0, len(envMap))
	for k, v := range envMap {
		result = append(result, k+"="+v)
	}
	return result
}

// indexByte 返回 c 在 s 中首次出现的位置，-1 表示未找到。
func indexByte(s string, c byte) int {
	for i := 0; i < len(s); i++ {
		if s[i] == c {
			return i
		}
	}
	return -1
}
