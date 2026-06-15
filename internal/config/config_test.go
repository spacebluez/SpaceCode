package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoad_ValidConfig(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	data := `
providers:
  - name: claude
    protocol: anthropic
    api_key: sk-ant-test
    model: claude-sonnet-4-6
    thinking: true
  - name: gpt
    protocol: openai
    api_key: sk-openai-test
    model: gpt-5
`
	if err := os.WriteFile(path, []byte(data), 0644); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("期望成功，得到错误: %v", err)
	}
	if len(cfg.Providers) != 2 {
		t.Fatalf("期望 2 个 provider，实际 %d", len(cfg.Providers))
	}
	if cfg.Providers[0].Name != "claude" {
		t.Errorf("期望第一个 provider 名为 claude，实际 %s", cfg.Providers[0].Name)
	}
	if cfg.Providers[0].Thinking != true {
		t.Errorf("期望 thinking 为 true")
	}
	if cfg.Providers[1].Name != "gpt" {
		t.Errorf("期望第二个 provider 名为 gpt，实际 %s", cfg.Providers[1].Name)
	}
}

func TestLoad_FileNotFound(t *testing.T) {
	_, err := Load("/nonexistent/path/config.yaml")
	if err == nil {
		t.Fatal("期望文件不存在返回错误")
	}
}

func TestLoad_InvalidYAML(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	os.WriteFile(path, []byte("providers: [[broken"), 0644)

	_, err := Load(path)
	if err == nil {
		t.Fatal("期望 YAML 解析错误")
	}
}

func TestLoad_EmptyProviders(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	os.WriteFile(path, []byte("providers: []"), 0644)

	_, err := Load(path)
	if err == nil {
		t.Fatal("期望空 providers 列表返回错误")
	}
}

func TestLoad_MissingField(t *testing.T) {
	tests := []struct {
		name    string
		yaml    string
		wantErr string
	}{
		{
			name: "missing name",
			yaml: `
providers:
  - protocol: anthropic
    api_key: sk-test
    model: claude
`,
			wantErr: "providers[0].name 不能为空",
		},
		{
			name: "missing protocol",
			yaml: `
providers:
  - name: test
    api_key: sk-test
    model: claude
`,
			wantErr: "providers[0].protocol 不能为空",
		},
		{
			name: "missing api_key",
			yaml: `
providers:
  - name: test
    protocol: anthropic
    model: claude
`,
			wantErr: "providers[0].api_key 不能为空",
		},
		{
			name: "missing model",
			yaml: `
providers:
  - name: test
    protocol: anthropic
    api_key: sk-test
`,
			wantErr: "providers[0].model 不能为空",
		},
		{
			name: "invalid protocol",
			yaml: `
providers:
  - name: test
    protocol: groq
    api_key: sk-test
    model: llama
`,
			wantErr: "protocol",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "config.yaml")
			os.WriteFile(path, []byte(tt.yaml), 0644)

			_, err := Load(path)
			if err == nil {
				t.Fatalf("期望返回错误")
			}
			if !contains(err.Error(), tt.wantErr) {
				t.Errorf("错误信息 %q 不包含预期内容 %q", err.Error(), tt.wantErr)
			}
		})
	}
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && searchString(s, sub)
}

func searchString(s, sub string) bool {
	for i := 0; i <= len(s)-len(sub); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
