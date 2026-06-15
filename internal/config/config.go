// Package config 负责读取并校验 .spacecode/config.yaml，产出 providers 列表。
package config

import (
	"fmt"
	"os"

	"gopkg.in/yaml.v3"
)

// ProviderConfig 描述一个 LLM provider 的连接配置。
type ProviderConfig struct {
	Name     string `yaml:"name"`     // 可读名称，状态栏左侧显示
	Protocol string `yaml:"protocol"` // "anthropic" | "openai"
	BaseURL  string `yaml:"base_url"` // 空则用 SDK 默认端点
	APIKey   string `yaml:"api_key"`  // API 密钥
	Model    string `yaml:"model"`    // 模型名，状态栏右侧显示
	Thinking bool   `yaml:"thinking"` // 仅 anthropic 生效
}

// Config 是配置文件的顶层结构。
type Config struct {
	Providers []ProviderConfig `yaml:"providers"`
}

// Load 读取并校验指定路径的 YAML 配置文件。
// 返回的 Config 保证所有 provider 都通过了校验。
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("无法读取配置文件 %s: %w", path, err)
	}

	var cfg Config
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("配置文件 YAML 解析失败: %w", err)
	}

	if len(cfg.Providers) == 0 {
		return nil, fmt.Errorf("配置文件中 providers 列表为空，至少需要一个 provider")
	}

	for i, p := range cfg.Providers {
		if err := validateProvider(i, p); err != nil {
			return nil, err
		}
	}

	return &cfg, nil
}

// validateProvider 校验单个 provider 配置的合法性。
func validateProvider(index int, p ProviderConfig) error {
	if p.Name == "" {
		return fmt.Errorf("providers[%d].name 不能为空", index)
	}
	if p.Protocol == "" {
		return fmt.Errorf("providers[%d].protocol 不能为空", index)
	}
	if p.Protocol != "anthropic" && p.Protocol != "openai" {
		return fmt.Errorf("providers[%d].protocol 值无效: %q，须为 \"anthropic\" 或 \"openai\"", index, p.Protocol)
	}
	if p.APIKey == "" {
		return fmt.Errorf("providers[%d].api_key 不能为空", index)
	}
	if p.Model == "" {
		return fmt.Errorf("providers[%d].model 不能为空", index)
	}
	return nil
}
