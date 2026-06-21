package prompt

import (
	"fmt"
	"strings"
	"testing"
)

func TestRenderBanner(t *testing.T) {
	result := RenderBanner("0.1.0", "/home/user")

	// 必须包含的三要素
	if !strings.Contains(result, CatBanner) {
		t.Error("横幅缺少 ASCII 猫")
	}
	if !strings.Contains(result, "spacecode v0.1.0") {
		t.Error("横幅缺少应用名和版本号")
	}
	if !strings.Contains(result, "/home/user") {
		t.Error("横幅缺少工作目录")
	}
	if !strings.Contains(result, "/exit") {
		t.Error("横幅缺少退出提示")
	}
}

func TestSystemPromptNotEmpty(t *testing.T) {
	result := BuildSystemPrompt()
	if result == "" {
		t.Error("BuildSystemPrompt 不应为空")
	}
	fmt.Println("BuildSystemPrompt length:", len(result))
}

func TestCatBannerNotEmpty(t *testing.T) {
	if CatBanner == "" {
		t.Error("CatBanner 不应为空")
	}
	fmt.Println("\n" + CatBanner)
}
