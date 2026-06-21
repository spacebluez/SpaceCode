package mcp

import (
	"os"
	"path/filepath"
	"testing"
)

// TestLoadConfig_Empty 无配置文件 → 空 Servers。
func TestLoadConfig_Empty(t *testing.T) {
	dir := t.TempDir()
	os.Setenv("MY_TOKEN", "secret123")
	defer os.Unsetenv("MY_TOKEN")

	cfg, err := LoadConfig(dir)
	if err != nil {
		t.Fatalf("LoadConfig 返回非预期 error: %v", err)
	}
	if len(cfg.Servers) != 0 {
		t.Errorf("空配置期望 0 server, got %d", len(cfg.Servers))
	}
}

// TestLoadConfig_UserOnly 仅用户级配置。
func TestLoadConfig_UserOnly(t *testing.T) {
	dir := t.TempDir()
	home := t.TempDir()
	t.Setenv("HOME", home)
	// 需要 mock os.UserHomeDir；直接用 t.Setenv 无效，改为手工写文件
	// 这里改为用 func 级 helper 验证 loadLayer 行为
	// 端到端通过写临时文件测试 LoadConfig。

	// 写用户级配置
	userConfigDir := filepath.Join(home, ".mewcode")
	os.MkdirAll(userConfigDir, 0755)
	userConfigPath := filepath.Join(userConfigDir, "config.yaml")
	os.WriteFile(userConfigPath, []byte(`
mcp_servers:
  github:
    type: stdio
    command: npx
    args: ["-y", "@modelcontextprotocol/server-github"]
`), 0644)

	cfg, err := LoadConfig(dir)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if _, ok := cfg.Servers["github"]; !ok {
		t.Error("用户级 server 'github' 应被加载")
	}
}

// TestLoadConfig_ProjectOnly 仅项目级配置。
func TestLoadConfig_ProjectOnly(t *testing.T) {
	dir := t.TempDir()

	projectPath := filepath.Join(dir, ".mewcode.yaml")
	os.WriteFile(projectPath, []byte(`
mcp_servers:
  local-sqlite:
    type: stdio
    command: python
    args: ["-m", "mcp_server_sqlite"]
`), 0644)

	cfg, err := LoadConfig(dir)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if _, ok := cfg.Servers["local-sqlite"]; !ok {
		t.Error("项目级 server 'local-sqlite' 应被加载")
	}
}

// TestLoadConfig_Merge 两层都有，同名 server 项目级覆盖用户级。
func TestLoadConfig_Merge(t *testing.T) {
	dir := t.TempDir()
	home := t.TempDir()
	t.Setenv("HOME", home)

	userConfigDir := filepath.Join(home, ".mewcode")
	os.MkdirAll(userConfigDir, 0755)
	os.WriteFile(filepath.Join(userConfigDir, "config.yaml"), []byte(`
mcp_servers:
  shared:
    type: stdio
    command: user-cmd
  user-only:
    type: http
    url: "https://user.example.com/mcp"
`), 0644)

	os.WriteFile(filepath.Join(dir, ".mewcode.yaml"), []byte(`
mcp_servers:
  shared:
    type: stdio
    command: project-cmd
  project-only:
    type: http
    url: "https://project.example.com/mcp"
`), 0644)

	cfg, err := LoadConfig(dir)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}

	// shared: 项目级覆盖
	s, ok := cfg.Servers["shared"]
	if !ok {
		t.Fatal("server 'shared' 应存在")
	}
	if s.Command != "project-cmd" {
		t.Errorf("shared command = %q, want %q (项目级应覆盖用户级)", s.Command, "project-cmd")
	}

	// user-only: 仅用户级
	if _, ok := cfg.Servers["user-only"]; !ok {
		t.Error("server 'user-only' 应保留")
	}

	// project-only: 仅项目级
	if _, ok := cfg.Servers["project-only"]; !ok {
		t.Error("server 'project-only' 应存在")
	}
}

// TestLoadConfig_InvalidYAML 格式非法 → 跳过该层，不 panic。
func TestLoadConfig_InvalidYAML(t *testing.T) {
	dir := t.TempDir()

	os.WriteFile(filepath.Join(dir, ".mewcode.yaml"), []byte(`this is not valid: yaml: ::: {{{`), 0644)

	cfg, err := LoadConfig(dir)
	if err != nil {
		t.Fatalf("格式非法时不应返回 error，got: %v", err)
	}
	if len(cfg.Servers) != 0 {
		t.Errorf("非法格式应跳过该层，server 数为 0，got %d", len(cfg.Servers))
	}
}

// TestExpandVars 变量展开。
func TestExpandVars(t *testing.T) {
	os.Setenv("DEFINED_VAR", "hello")
	defer os.Unsetenv("DEFINED_VAR")

	// 已定义
	out, undef := expandVars("prefix_${DEFINED_VAR}_suffix")
	if out != "prefix_hello_suffix" {
		t.Errorf("展开后 = %q, want %q", out, "prefix_hello_suffix")
	}
	if len(undef) != 0 {
		t.Errorf("已定义变量不应产生 undefined，got %v", undef)
	}

	// 未定义
	out, undef = expandVars("${UNDEFINED_VAR}")
	if out != "" {
		t.Errorf("未定义变量应展开为空串，got %q", out)
	}
	if len(undef) != 1 || undef[0] != "UNDEFINED_VAR" {
		t.Errorf("undefined 列表 = %v, want [UNDEFINED_VAR]", undef)
	}

	// 无变量引用
	out, undef = expandVars("plain text")
	if out != "plain text" {
		t.Errorf("无变量应原样返回，got %q", out)
	}
	if len(undef) != 0 {
		t.Errorf("无变量不应有 undefined，got %v", undef)
	}

	// 多个引用
	os.Setenv("A", "1")
	os.Setenv("B", "2")
	out, undef = expandVars("${A}_${B}_${C}")
	if out != "1_2_" {
		t.Errorf("多变量展开 = %q, want %q", out, "1_2_")
	}
	if len(undef) != 1 || undef[0] != "C" {
		t.Errorf("undefined = %v, want [C]", undef)
	}
	os.Unsetenv("A")
	os.Unsetenv("B")
}

// TestValidateServer 字段校验。
func TestValidateServer(t *testing.T) {
	tests := []struct {
		name   string
		srv    rawServer
		wantOK bool
	}{
		{"stdio 合法", rawServer{Type: "stdio", Command: "npx"}, true},
		{"stdio 缺 command", rawServer{Type: "stdio"}, false},
		{"http 合法", rawServer{Type: "http", URL: "https://example.com"}, true},
		{"http 缺 url", rawServer{Type: "http"}, false},
		{"type 非法", rawServer{Type: "sse"}, false},
		{"type 缺失", rawServer{}, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, ok := validateServer("test", tt.srv)
			if ok != tt.wantOK {
				t.Errorf("validateServer = %v, want %v", ok, tt.wantOK)
			}
		})
	}
}

// TestMergeServers 合并逻辑。
func TestMergeServers(t *testing.T) {
	user := map[string]*rawServer{
		"a": {Type: "stdio", Command: "user-a"},
		"b": {Type: "stdio", Command: "user-b"},
	}
	project := map[string]*rawServer{
		"b": {Type: "stdio", Command: "project-b"},
		"c": {Type: "http", URL: "project-c"},
	}

	merged := mergeServers(user, project)

	if merged["a"].Command != "user-a" {
		t.Error("a 应保留用户级")
	}
	if merged["b"].Command != "project-b" {
		t.Error("b 应被项目级覆盖")
	}
	if merged["c"].URL != "project-c" {
		t.Error("c 应被项目级新增")
	}
}

// TestApplyExpansion_NoExpandCommand 验证 command/args 不展开。
func TestApplyExpansion_NoExpandCommand(t *testing.T) {
	os.Setenv("CMD", "evil")
	defer os.Unsetenv("CMD")

	srv := &rawServer{
		Type:    "stdio",
		Command: "${CMD}",
		Args:    []string{"${CMD}"},
		Env:     map[string]string{"TOKEN": "${CMD}"},
	}

	applyExpansion("test", srv)

	// command/args 不展开（expandVars 只对 env/headers 的值调用）
	if srv.Command != "${CMD}" {
		t.Errorf("Command 不应展开，got %q", srv.Command)
	}
	if srv.Args[0] != "${CMD}" {
		t.Errorf("Args 不应展开，got %q", srv.Args[0])
	}
	// env 应展开
	if srv.Env["TOKEN"] != "evil" {
		t.Errorf("Env 应展开为 'evil'，got %q", srv.Env["TOKEN"])
	}
}

// TestLoadConfig_TypeField 验证 type 字段判定的集成测试。
func TestLoadConfig_TypeField(t *testing.T) {
	dir := t.TempDir()
	home := t.TempDir()
	t.Setenv("HOME", home)

	userConfigDir := filepath.Join(home, ".mewcode")
	os.MkdirAll(userConfigDir, 0755)
	os.WriteFile(filepath.Join(userConfigDir, "config.yaml"), []byte(`
mcp_servers:
  a:
    type: stdio
    command: ls
  b:
    type: http
    url: "https://example.com"
  c:
    # type 缺失
    command: bad
  d:
    type: invalid-type
    url: "https://example.com"
`), 0644)

	cfg, err := LoadConfig(dir)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if _, ok := cfg.Servers["a"]; !ok {
		t.Error("合法 stdio server 应存在")
	}
	if _, ok := cfg.Servers["b"]; !ok {
		t.Error("合法 http server 应存在")
	}
	if _, ok := cfg.Servers["c"]; ok {
		t.Error("缺失 type 的 server 应被跳过")
	}
	if _, ok := cfg.Servers["d"]; ok {
		t.Error("非法 type 的 server 应被跳过")
	}
}
