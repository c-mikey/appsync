//go:build windows

package ai

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// npm generates .cmd wrappers on Windows. Go cannot reliably pass a multiline
// prompt to these through a shell. Resolve the declared bin and use argv.
func launchPath(kind ProviderKind, path string) (string, []string, error) {
	ext := strings.ToLower(filepath.Ext(path))
	if ext != ".bat" && ext != ".cmd" {
		return path, nil, nil
	}
	bin := strings.ToLower(strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)))
	pkg := ""
	if kind == "" && bin == "npm" {
		pkg = "npm"
	} else if spec, ok := GetCLIInstallSpec(kind); ok {
		pkg = spec.NPMPackage
		if i := strings.LastIndex(pkg, "@"); i > 0 {
			pkg = pkg[:i]
		}
	}
	if pkg == "" {
		return "", nil, errors.New("请指定可直接运行的程序，无法向批处理文件安全传递查源信息")
	}
	dir := filepath.Dir(path)
	root := filepath.Join(dir, "node_modules", filepath.FromSlash(pkg))
	entry, err := packageEntry(root, pkg, bin)
	if err != nil {
		return "", nil, err
	}
	switch strings.ToLower(filepath.Ext(entry)) {
	case ".exe":
		return entry, nil, nil
	case ".js", ".mjs", ".cjs", "":
		node := filepath.Join(dir, "node.exe")
		if st, err := os.Stat(node); err != nil || !st.Mode().IsRegular() {
			_, node = findBinaryWindows([]string{"node.exe"})
		}
		if node != "" && filepath.IsAbs(node) {
			return node, []string{entry}, nil
		}
		return "", nil, errors.New("找不到 Node.js，请检查安装目录和 PATH")
	default:
		return "", nil, errors.New("命令行工具入口格式不受支持，请在设置中指定可执行文件")
	}
}

func packageEntry(root, pkg, bin string) (string, error) {
	bad := errors.New("未找到与命令行工具匹配的 npm 入口，请检查安装来源或指定可执行文件")
	var manifest struct {
		Name string          `json:"name"`
		Bin  json.RawMessage `json:"bin"`
	}
	data, err := os.ReadFile(filepath.Join(root, "package.json"))
	if err != nil || json.Unmarshal(data, &manifest) != nil || manifest.Name != pkg {
		return "", bad
	}
	var entry string
	if json.Unmarshal(manifest.Bin, &entry) != nil {
		var bins map[string]string
		if json.Unmarshal(manifest.Bin, &bins) != nil {
			return "", bad
		}
		entry = bins[bin]
	} else if filepath.Base(pkg) != bin {
		return "", bad
	}
	entry = filepath.FromSlash(entry)
	if !filepath.IsLocal(entry) {
		return "", bad
	}
	actualRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", bad
	}
	actual, err := filepath.EvalSymlinks(filepath.Join(root, entry))
	if err != nil {
		return "", bad
	}
	rel, err := filepath.Rel(actualRoot, actual)
	if err != nil || !filepath.IsLocal(rel) {
		return "", bad
	}
	if st, err := os.Stat(actual); err != nil || !st.Mode().IsRegular() {
		return "", bad
	}
	return actual, nil
}
