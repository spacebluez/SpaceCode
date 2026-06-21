// Package mcp 提供 MCP（Model Context Protocol）客户端：
// 配置加载、server 连接管理、远端工具适配为内置 tool.Tool。
package mcp

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"

	"gopkg.in/yaml.v3"
)

// Config 是 mcp_servers 在内存中的归一化形式（已展开 ${VAR}、已合并、已校验）。
type Config struct {
	Servers map[string]ServerConfig // key = server 名
}

// ServerConfig 是单个 MCP server 的完整定义。
type ServerConfig struct {
	Type    string            // "stdio" | "http"
	Command string            // stdio 必填
	Args    []string          // stdio 可选
	Env     map[string]string // stdio 可选（已展开）
	URL     string            // http 必填
	Headers map[string]string // http 可选（已展开）
}

// rawConfig 对应 YAML 中的 mcp_servers 段（字段松散，尚未校验）。
type rawConfig struct {
	McpServers map[string]rawServer `yaml:"mcp_servers"`
}

// rawServer 含单个 server 定义的全部可能字段（尚未展开 / 校验）。
type rawServer struct {
	Type    string            `yaml:"type"`
	Command string            `yaml:"command"`
	Args    []string          `yaml:"args"`
	Env     map[string]string `yaml:"env"`
	URL     string            `yaml:"url"`
	Headers map[string]string `yaml:"headers"`
}

// varNameRE 匹配 ${VAR_NAME} 形式的变量引用。
var varNameRE = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)\}`)

// LoadConfig 加载并合并两层配置，返回归一化的 Config。
// root 是项目根目录（用来定位 <root>/.mewcode.yaml）。
// 文件不存在视为空层；格式非法跳过该层并 stderr 告警。
// 永不返回 error（签名留 error 仅为未来扩展，当前实现恒为 nil）。
func LoadConfig(root string) (Config, error) {
	cfg := Config{
		Servers: make(map[string]ServerConfig),
	}

	// 用户级：~/.mewcode/config.yaml
	home := ""
	if uhd, err := os.UserHomeDir(); err == nil {
		home = uhd
	}
	userPath := ""
	if home != "" {
		userPath = filepath.Join(home, ".mewcode", "config.yaml")
	}

	// 项目级：<root>/.mewcode.yaml
	projectPath := filepath.Join(root, ".mewcode.yaml")

	userRaw := loadLayer(userPath)
	projectRaw := loadLayer(projectPath)

	// 对每层展开 ${VAR}
	for name := range userRaw {
		applyExpansion(name, userRaw[name])
	}
	for name := range projectRaw {
		applyExpansion(name, projectRaw[name])
	}

	// 合并：项目级覆盖用户级
	merged := mergeServers(userRaw, projectRaw)

	// 逐 server 校验，组装 Config
	for name, rs := range merged {
		sc, ok := validateServer(name, *rs)
		if ok {
			cfg.Servers[name] = sc
		}
	}

	return cfg, nil
}

// loadLayer 加载单层 YAML，返回 map[name]*rawServer。
// 文件不存在返回空 map；格式非法返回空 map 并 stderr 告警。
func loadLayer(path string) map[string]*rawServer {
	if path == "" {
		return make(map[string]*rawServer)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		if !os.IsNotExist(err) {
			fmt.Fprintf(os.Stderr, "[mcp] warn: 读取配置 %s 失败: %v\n", path, err)
		}
		return make(map[string]*rawServer)
	}

	var raw rawConfig
	if err := yaml.Unmarshal(data, &raw); err != nil {
		fmt.Fprintf(os.Stderr, "[mcp] warn: 解析配置 %s 失败: %v\n", path, err)
		return make(map[string]*rawServer)
	}

	if raw.McpServers == nil {
		return make(map[string]*rawServer)
	}

	// 转为 map[string]*rawServer
	result := make(map[string]*rawServer, len(raw.McpServers))
	for name, srv := range raw.McpServers {
		srv := srv // 副本
		result[name] = &srv
	}
	return result
}

// expandVars 展开字符串中的 ${VAR} 引用。
// 返回展开后的字符串和未定义变量名列表（供告警）。
func expandVars(s string) (out string, undefined []string) {
	var undef []string

	result := varNameRE.ReplaceAllStringFunc(s, func(match string) string {
		// 提取变量名（去掉 ${ 和 }）
		varName := match[2 : len(match)-1]
		val, ok := os.LookupEnv(varName)
		if !ok {
			undef = append(undef, varName)
			return ""
		}
		return val
	})

	return result, undef
}

// applyExpansion 对 server 的 env 和 headers 值展开 ${VAR}。
// 未定义变量在 stderr 输出一次性告警。
func applyExpansion(serverName string, srv *rawServer) {
	allUndef := make(map[string]bool)

	// 展开 env
	expandedEnv := make(map[string]string, len(srv.Env))
	for k, v := range srv.Env {
		out, undef := expandVars(v)
		expandedEnv[k] = out
		for _, u := range undef {
			allUndef[u] = true
		}
	}
	srv.Env = expandedEnv

	// 展开 headers
	expandedHeaders := make(map[string]string, len(srv.Headers))
	for k, v := range srv.Headers {
		out, undef := expandVars(v)
		expandedHeaders[k] = out
		for _, u := range undef {
			allUndef[u] = true
		}
	}
	srv.Headers = expandedHeaders

	// 告警未定义变量（去重）
	for v := range allUndef {
		fmt.Fprintf(os.Stderr, "[mcp] warn: undefined env var ${%s} referenced by server %s\n", v, serverName)
	}
}

// mergeServers 按 server 名合并两层：项目级同名完整覆盖用户级。
func mergeServers(user, project map[string]*rawServer) map[string]*rawServer {
	result := make(map[string]*rawServer, len(user)+len(project))

	for k, v := range user {
		result[k] = v
	}
	for k, v := range project {
		result[k] = v // 项目级完整覆盖
	}

	return result
}

// validateServer 校验单个 server 定义，返回 ServerConfig 和是否通过。
func validateServer(name string, srv rawServer) (ServerConfig, bool) {
	// type 必为 "stdio" 或 "http"
	switch srv.Type {
	case "stdio":
		if srv.Command == "" {
			fmt.Fprintf(os.Stderr, "[mcp] warn: skip server %s: stdio 类型缺少 command\n", name)
			return ServerConfig{}, false
		}
		return ServerConfig{
			Type:    srv.Type,
			Command: srv.Command,
			Args:    srv.Args,
			Env:     srv.Env,
		}, true

	case "http":
		if srv.URL == "" {
			fmt.Fprintf(os.Stderr, "[mcp] warn: skip server %s: http 类型缺少 url\n", name)
			return ServerConfig{}, false
		}
		return ServerConfig{
			Type:    srv.Type,
			URL:     srv.URL,
			Headers: srv.Headers,
		}, true

	default:
		fmt.Fprintf(os.Stderr, "[mcp] warn: skip server %s: 未知 type %q（需为 \"stdio\" 或 \"http\"）\n", name, srv.Type)
		return ServerConfig{}, false
	}
}
