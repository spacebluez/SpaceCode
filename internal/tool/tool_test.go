package tool

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// ===== 注册中心测试 =====

func TestRegistry_Definitions(t *testing.T) {
	r := NewDefaultRegistry()
	defs := r.Definitions()
	if len(defs) != 6 {
		t.Errorf("期望 6 条定义，得到 %d", len(defs))
	}
	names := []string{"read_file", "write_file", "edit_file", "bash", "glob", "grep"}
	for i, n := range names {
		if i < len(defs) && defs[i].Name != n {
			t.Errorf("第 %d 条期望 %s，得到 %s", i, n, defs[i].Name)
		}
	}
}

func TestRegistry_Get(t *testing.T) {
	r := NewDefaultRegistry()
	tool, ok := r.Get("read_file")
	if !ok {
		t.Fatal("read_file 未被注册")
	}
	if tool.Name() != "read_file" {
		t.Errorf("名称不匹配: %s", tool.Name())
	}

	_, ok = r.Get("nonexistent")
	if ok {
		t.Error("不应命中未注册的工具")
	}
}

func TestRegistry_ExecuteUnknown(t *testing.T) {
	r := NewDefaultRegistry()
	result := r.Execute(context.Background(), "nonexistent", nil)
	if !result.IsError {
		t.Error("未知工具应返回 IsError")
	}
	if !strings.Contains(result.Content, "未知工具") {
		t.Errorf("错误信息应包含 '未知工具': %s", result.Content)
	}
}

// ===== read_file 测试 =====

func TestReadFile_Success(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "test.txt")
	content := "line1\nline2\nline3\n"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	tool := &readFileTool{}
	args, _ := json.Marshal(readFileArgs{Path: path})
	result := tool.Execute(context.Background(), args)
	if result.IsError {
		t.Fatalf("应成功但得到错误: %s", result.Content)
	}
	if !strings.Contains(result.Content, "1\tline1") {
		t.Errorf("应包含行号: %s", result.Content)
	}
	if !strings.Contains(result.Content, "3\tline3") {
		t.Errorf("应包含第 3 行: %s", result.Content)
	}
}

func TestReadFile_NotFound(t *testing.T) {
	tool := &readFileTool{}
	args, _ := json.Marshal(readFileArgs{Path: "/nonexistent/file.txt"})
	result := tool.Execute(context.Background(), args)
	if !result.IsError {
		t.Error("不存在的文件应返回 IsError")
	}
}

func TestReadFile_Directory(t *testing.T) {
	dir := t.TempDir()
	tool := &readFileTool{}
	args, _ := json.Marshal(readFileArgs{Path: dir})
	result := tool.Execute(context.Background(), args)
	if !result.IsError {
		t.Error("目录应返回 IsError")
	}
	if !strings.Contains(result.Content, "目录") {
		t.Errorf("错误信息应包含 '目录': %s", result.Content)
	}
}

func TestReadFile_EmptyArgs(t *testing.T) {
	r := NewDefaultRegistry()
	result := r.Execute(context.Background(), "read_file", json.RawMessage(""))
	if !result.IsError {
		t.Error("空参数应返回 IsError")
	}
}

// ===== write_file 测试 =====

func TestWriteFile_Success(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "output.txt")
	content := "hello world"

	tool := &writeFileTool{}
	args, _ := json.Marshal(writeFileArgs{Path: path, Content: content})
	result := tool.Execute(context.Background(), args)
	if result.IsError {
		t.Fatalf("写入失败: %s", result.Content)
	}

	// 验证磁盘
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != content {
		t.Errorf("内容不匹配: 期望 %q，得到 %q", content, string(data))
	}
}

func TestWriteFile_NestedDir(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a", "b", "c.txt")
	content := "nested"

	tool := &writeFileTool{}
	args, _ := json.Marshal(writeFileArgs{Path: path, Content: content})
	result := tool.Execute(context.Background(), args)
	if result.IsError {
		t.Fatalf("嵌套路径写入失败: %s", result.Content)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != content {
		t.Errorf("内容不匹配: %s", string(data))
	}
}

// ===== edit_file 测试 =====

func TestEditFile_Success(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "edit.txt")
	original := "hello world"
	if err := os.WriteFile(path, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}

	tool := &editFileTool{}
	args, _ := json.Marshal(editFileArgs{Path: path, OldString: "world", NewString: "golang"})
	result := tool.Execute(context.Background(), args)
	if result.IsError {
		t.Fatalf("替换失败: %s", result.Content)
	}

	data, _ := os.ReadFile(path)
	if string(data) != "hello golang" {
		t.Errorf("内容不匹配: %s", string(data))
	}
}

func TestEditFile_NoMatch(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "edit.txt")
	os.WriteFile(path, []byte("hello"), 0o644)

	tool := &editFileTool{}
	args, _ := json.Marshal(editFileArgs{Path: path, OldString: "nonexistent", NewString: "x"})
	result := tool.Execute(context.Background(), args)
	if !result.IsError {
		t.Fatal("0 处匹配应返回 IsError")
	}
	if !strings.Contains(result.Content, "未找到匹配") {
		t.Errorf("错误信息应包含 '未找到匹配': %s", result.Content)
	}
}

func TestEditFile_MultipleMatches(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "edit.txt")
	os.WriteFile(path, []byte("foo foo foo"), 0o644)

	tool := &editFileTool{}
	args, _ := json.Marshal(editFileArgs{Path: path, OldString: "foo", NewString: "bar"})
	result := tool.Execute(context.Background(), args)
	if !result.IsError {
		t.Fatal("多处匹配应返回 IsError")
	}
	if !strings.Contains(result.Content, "不唯一") {
		t.Errorf("错误信息应包含 '不唯一': %s", result.Content)
	}
	if !strings.Contains(result.Content, "3") {
		t.Errorf("错误信息应包含匹配数量: %s", result.Content)
	}
}

// ===== bash 测试 =====

func TestBash_Echo(t *testing.T) {
	ctx := context.Background()
	tool := &bashTool{}
	args, _ := json.Marshal(bashArgs{Command: "echo hello"})
	result := tool.Execute(ctx, args)
	if result.IsError {
		t.Fatalf("echo 应成功: %s", result.Content)
	}
	if !strings.Contains(result.Content, "hello") {
		t.Errorf("输出应包含 'hello': %s", result.Content)
	}
}

func TestBash_ExitCode(t *testing.T) {
	ctx := context.Background()
	tool := &bashTool{}
	args, _ := json.Marshal(bashArgs{Command: "exit 1"})
	result := tool.Execute(ctx, args)
	// 非零退出不设 IsError（按计划）
	if result.IsError {
		t.Error("非零退出不应设 IsError")
	}
	if !strings.Contains(result.Content, "[exit_code: 1]") {
		t.Errorf("应包含退出码: %s", result.Content)
	}
}

func TestBash_Timeout(t *testing.T) {
	tool := &bashTool{}
	args, _ := json.Marshal(bashArgs{Command: "sleep 10"})
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	result := tool.Execute(ctx, args)
	if !result.IsError {
		t.Fatal("超时应返回 IsError")
	}
	if !strings.Contains(result.Content, "超时") {
		t.Errorf("应包含 '超时': %s", result.Content)
	}
}

// ===== glob 测试 =====

func TestGlob_FindGoFiles(t *testing.T) {
	// 在当前项目中搜索
	ctx := context.Background()
	tool := &globTool{}
	args, _ := json.Marshal(globArgs{Pattern: "**/*.go", Path: "."})
	result := tool.Execute(ctx, args)
	if result.IsError {
		t.Fatalf("glob 失败: %s", result.Content)
	}
	if !strings.Contains(result.Content, ".go") {
		t.Errorf("应命中 .go 文件: %s", result.Content)
	}
}

func TestGlob_NoMatch(t *testing.T) {
	ctx := context.Background()
	tool := &globTool{}
	args, _ := json.Marshal(globArgs{Pattern: "*.nonexistent_ext", Path: "."})
	result := tool.Execute(ctx, args)
	if result.IsError {
		t.Fatalf("无匹配不应是错误: %s", result.Content)
	}
	if !strings.Contains(result.Content, "无匹配") {
		t.Errorf("应提示 '无匹配': %s", result.Content)
	}
}

func TestGlob_TempDir(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "a.go"), []byte("package p"), 0o644)
	os.WriteFile(filepath.Join(dir, "b.txt"), []byte("text"), 0o644)

	ctx := context.Background()
	tool := &globTool{}
	args, _ := json.Marshal(globArgs{Pattern: "*.go", Path: dir})
	result := tool.Execute(ctx, args)
	if result.IsError {
		t.Fatalf("glob 失败: %s", result.Content)
	}
	if !strings.Contains(result.Content, "a.go") {
		t.Errorf("应包含 a.go: %s", result.Content)
	}
	if strings.Contains(result.Content, "b.txt") {
		t.Errorf("不应包含 b.txt: %s", result.Content)
	}
}

// ===== grep 测试 =====

func TestGrep_FindKeyword(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "test.go"), []byte("package test\nfunc main() {\n\tprintln(\"hi\")\n}\n"), 0o644)

	ctx := context.Background()
	tool := &grepTool{}
	args, _ := json.Marshal(grepArgs{Pattern: "println", Path: dir})
	result := tool.Execute(ctx, args)
	if result.IsError {
		t.Fatalf("grep 失败: %s", result.Content)
	}
	if !strings.Contains(result.Content, "println") {
		t.Errorf("应命中 'println': %s", result.Content)
	}
	if !strings.Contains(result.Content, "test.go") {
		t.Errorf("应包含文件名: %s", result.Content)
	}
}

func TestGrep_InvalidRegex(t *testing.T) {
	ctx := context.Background()
	tool := &grepTool{}
	args, _ := json.Marshal(grepArgs{Pattern: "[invalid", Path: "."})
	result := tool.Execute(ctx, args)
	if !result.IsError {
		t.Fatal("非法正则应返回 IsError")
	}
}

func TestGrep_NoMatch(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "test.txt"), []byte("hello"), 0o644)

	ctx := context.Background()
	tool := &grepTool{}
	args, _ := json.Marshal(grepArgs{Pattern: "nonexistent_pattern_xyz", Path: dir})
	result := tool.Execute(ctx, args)
	if result.IsError {
		t.Fatalf("无命中不应是错误: %s", result.Content)
	}
	if !strings.Contains(result.Content, "无命中") {
		t.Errorf("应提示 '无命中': %s", result.Content)
	}
}

func TestGrep_WithGlob(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "a.go"), []byte("package a\nvar x = 1\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "b.txt"), []byte("var x = 1\n"), 0o644)

	ctx := context.Background()
	tool := &grepTool{}
	args, _ := json.Marshal(grepArgs{Pattern: "var x", Path: dir, Glob: "*.go"})
	result := tool.Execute(ctx, args)
	if result.IsError {
		t.Fatalf("grep 失败: %s", result.Content)
	}
	if !strings.Contains(result.Content, "a.go") {
		t.Errorf("应包含 a.go: %s", result.Content)
	}
	if strings.Contains(result.Content, "b.txt") {
		t.Errorf("不应包含 b.txt（glob 过滤）: %s", result.Content)
	}
}

// ===== truncate 测试 =====

func TestTruncate_Lines(t *testing.T) {
	lines := strings.Repeat("line\n", 100)
	result := truncate(lines, 10, 10000)
	if strings.Count(result, "\n") > 10 {
		t.Errorf("应截断行数")
	}
	if !strings.Contains(result, "[truncated]") {
		t.Error("应包含 [truncated]")
	}
}

func TestTruncate_Chars(t *testing.T) {
	s := strings.Repeat("a", 5000)
	result := truncate(s, 10000, 100)
	if len(result) > 200 {
		t.Errorf("应截断字符数: got %d chars", len(result))
	}
	if !strings.Contains(result, "[truncated]") {
		t.Error("应包含 [truncated]")
	}
}
