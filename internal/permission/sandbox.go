package permission

import (
	"os"
	"path/filepath"
	"strings"
)

// resolveRoot 将传入的 root 路径规整为绝对路径并解析符号链接。
func resolveRoot(root string) (string, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(abs)
}

// evalSymlinksOrAncestor 对存在的目标调用 EvalSymlinks；不存在则逐级回退到最近已存在祖先目录，
// 解析符号链接后拼回剩余段。覆盖「新建文件、含未创建中间目录」场景（N2）。
func evalSymlinksOrAncestor(abs string) string {
	// 先检查路径本身是否存在
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		return resolved
	}

	// 不存在：逐级向上找最近已存在祖先
	remaining := []string{}
	dir := abs
	for {
		parent := filepath.Dir(dir)
		if parent == dir {
			// 已到根目录，无法继续回退
			break
		}
		remaining = append([]string{filepath.Base(dir)}, remaining...)
		dir = parent

		if resolved, err := filepath.EvalSymlinks(dir); err == nil {
			// 找到已存在祖先，解析后拼回剩余段
			parts := append([]string{resolved}, remaining...)
			return filepath.Join(parts...)
		}
	}

	// 最终回退：返回原路径
	return abs
}

// sandboxOK 判断给定路径是否在项目根目录内（N2）。
// 空 path 视为 root；相对路径相对 root 解析；先解析符号链接再前缀比对。
func (e *Engine) sandboxOK(path string) bool {
	if path == "" {
		path = e.root
	}

	abs := path
	if !filepath.IsAbs(abs) {
		abs = filepath.Join(e.root, path)
	}

	resolved := evalSymlinksOrAncestor(abs)

	sep := string(os.PathSeparator)
	return resolved == e.root || strings.HasPrefix(resolved, e.root+sep)
}
