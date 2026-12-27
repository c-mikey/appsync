package ai

import "strings"

// Use the same registry and package the user was shown, including scoped packages.
func installNPMArgs(pkg string) []string {
	args := []string{"install", "-g", pkg, "--no-audit", "--no-fund", "--registry=https://registry.npmjs.org/"}
	if scope, _, ok := strings.Cut(pkg, "/"); ok && strings.HasPrefix(scope, "@") {
		args = append(args, "--"+scope+":registry=https://registry.npmjs.org/")
	}
	return args
}

func nodeResult(name, path string) CLIInstallResult {
	res := CLIInstallResult{Name: name, InstalledPath: path, DocsURL: "https://nodejs.org/"}
	if path != "" {
		res.Success = true
		res.Message = "已检测到 npm，可以继续安装工具。"
	} else {
		res.Message = "安装程序已退出，但未检测到 npm。请检查 Node.js 安装目录和 PATH 后重试。"
	}
	return res
}
