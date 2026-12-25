package scanner

import (
	"debug/buildinfo"
	"encoding/json"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// ElectronPedigree Electron 应用的更新配置或 package.json 身世信息
type ElectronPedigree struct {
	Provider   string
	Owner      string
	Repo       string
	URL        string
	Repository string
	Homepage   string
}

func (e *ElectronPedigree) GitHubRepo() string {
	if e == nil {
		return ""
	}
	if strings.EqualFold(e.Provider, "github") {
		return validGitHubRepo(e.Owner + "/" + e.Repo)
	}
	return extractGitHubReleaseRepo(e.URL)
}

var ghRepoRe = regexp.MustCompile(`(?i)^[a-z0-9][a-z0-9-]*/[a-z0-9_.-]+$`)

func extractGitHubRepoFromURL(raw string) string {
	u := parseGitHubURL(raw)
	if u == nil {
		return ""
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) < 2 {
		return ""
	}
	return validGitHubRepo(parts[0] + "/" + parts[1])
}

func validGitHubRepo(repo string) string {
	repo = strings.TrimSuffix(strings.TrimSpace(repo), ".git")
	if !ghRepoRe.MatchString(repo) || strings.HasSuffix(repo, "/.") || strings.HasSuffix(repo, "/..") {
		return ""
	}
	return repo
}

func parseGitHubURL(raw string) *url.URL {
	raw = strings.TrimSpace(raw)
	raw = strings.TrimPrefix(raw, "git+")
	if path, ok := strings.CutPrefix(raw, "git@github.com:"); ok {
		raw = "https://github.com/" + path
	}
	u, err := url.Parse(raw)
	if err != nil || !strings.EqualFold(u.Hostname(), "github.com") || u.Port() != "" {
		return nil
	}
	switch u.Scheme {
	case "https", "http":
		if u.User != nil {
			return nil
		}
		return u
	case "git", "ssh":
		return u
	default:
		return nil
	}
}

func extractGitHubReleaseRepo(raw string) string {
	u := parseGitHubURL(raw)
	if u == nil || (u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) < 3 || !strings.EqualFold(parts[2], "releases") {
		return ""
	}
	return validGitHubRepo(parts[0] + "/" + parts[1])
}

func publicMetadataURL(raw string) *url.URL {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.Port() != "" {
		return nil
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if !strings.Contains(host, ".") || net.ParseIP(host) != nil ||
		strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") || strings.HasSuffix(host, ".localhost") {
		return nil
	}
	u.RawQuery, u.Fragment = "", ""
	u.ForceQuery = false
	return u
}

func metadataHomepage(raw string) string {
	u := publicMetadataURL(raw)
	if u == nil || IsMachineUpdaterURL(u.String()) {
		return ""
	}
	return u.String()
}

// DetectGoBuildInfo 直接利用 Go 标准库 debug/buildinfo 提取 Go 编译程序的模块仓库路径
func DetectGoBuildInfo(exePath string) string {
	info, err := buildinfo.ReadFile(exePath)
	if err != nil || info == nil {
		return ""
	}
	if info.Main.Path != "" && info.Main.Path != "command-line-arguments" {
		return info.Main.Path
	}
	if info.Path != "" && info.Path != "command-line-arguments" {
		return info.Path
	}
	return ""
}

// DetectElectronPedigree 检查同级或上级 resources/app-update.yml 与 resources/app/package.json
func DetectElectronPedigree(exePath string) *ElectronPedigree {
	dir := filepath.Dir(exePath)
	resDir := filepath.Join(dir, "resources")
	if st, err := os.Stat(resDir); err != nil || !st.IsDir() {
		if !mayUseParentResources(dir) {
			return nil
		}
		name := "resources"
		if strings.EqualFold(filepath.Base(dir), "MacOS") {
			name = "Resources"
		}
		resDir = filepath.Join(filepath.Dir(dir), name)
		if st2, err2 := os.Stat(resDir); err2 != nil || !st2.IsDir() {
			return nil
		}
	}

	ep := &ElectronPedigree{}
	hasData := false

	updPath := filepath.Join(resDir, "app-update.yml")
	if raw, err := os.ReadFile(updPath); err == nil {
		txt := string(raw)
		ep.Provider = matchYAMLField(txt, "provider")
		ep.Owner = matchYAMLField(txt, "owner")
		ep.Repo = matchYAMLField(txt, "repo")
		ep.URL = matchYAMLField(txt, "url")
		if ep.Provider != "" || ep.Repo != "" || ep.URL != "" {
			hasData = true
		}
	}

	pkgPath := filepath.Join(resDir, "app", "package.json")
	if raw, err := os.ReadFile(pkgPath); err == nil {
		var pj map[string]any
		if json.Unmarshal(raw, &pj) == nil {
			if hp, ok := pj["homepage"].(string); ok && hp != "" {
				ep.Homepage = hp
				hasData = true
			}
			switch r := pj["repository"].(type) {
			case string:
				if r != "" {
					ep.Repository = r
					hasData = true
				}
			case map[string]any:
				if u, ok := r["url"].(string); ok && u != "" {
					ep.Repository = u
					hasData = true
				}
			}
		}
	}

	if hasData {
		return ep
	}
	if _, err := os.Stat(filepath.Join(resDir, "app.asar")); err == nil {
		return ep
	}
	return nil
}

func mayUseParentResources(dir string) bool {
	leaf := strings.ToLower(filepath.Base(dir))
	return leaf == "macos" || leaf == "bin" || versionedAppDir.MatchString(leaf)
}

// AppUpdaterPedigree 现代桌面框架（NSH / Tauri / 自定义更新器）自带的 JSON 更新配置身世信息
type AppUpdaterPedigree struct {
	AppID       string
	Name        string
	Version     string
	GitHubRepo  string
	HomepageURL string
	SourceFile  string
}

// DetectAppUpdaterPedigree 探测同级及常见子目录中的现代更新器清单（如 nsh/assets/nsh-updater.json、updater.json 等）
func DetectAppUpdaterPedigree(exePath string) *AppUpdaterPedigree {
	dir := filepath.Dir(exePath)
	parent := filepath.Dir(dir)
	cands := []string{
		filepath.Join(dir, "nsh", "assets", "nsh-updater.json"),
		filepath.Join(dir, "nsh", "app.json"),
		filepath.Join(dir, "updater.json"),
		filepath.Join(dir, "app-update.json"),
		filepath.Join(dir, "resources", "updater.json"),
	}
	if mayUseParentResources(dir) {
		cands = append(cands,
			filepath.Join(parent, "Resources", "nsh", "assets", "nsh-updater.json"),
			filepath.Join(parent, "Resources", "updater.json"),
		)
	}

	res := &AppUpdaterPedigree{}
	found := false

	for _, p := range cands {
		raw, err := os.ReadFile(p)
		if err != nil || len(raw) == 0 || len(raw) > 256*1024 {
			continue
		}
		var obj map[string]any
		if json.Unmarshal(raw, &obj) != nil {
			continue
		}
		if res.AppID == "" {
			if v, ok := obj["id"].(string); ok {
				res.AppID = strings.TrimSpace(v)
			}
		}
		if res.Name == "" {
			if v, ok := obj["name"].(string); ok {
				res.Name = strings.TrimSpace(v)
			}
		}
		if res.Version == "" {
			if v, ok := obj["version"].(string); ok {
				res.Version = strings.TrimSpace(v)
			}
		}
		if res.GitHubRepo == "" {
			if v, ok := obj["github"].(string); ok {
				res.GitHubRepo = validGitHubRepo(v)
				if res.GitHubRepo == "" {
					res.GitHubRepo = extractGitHubRepoFromURL(v)
				}
			}
		}
		if homepage, ok := obj["homepage"].(string); ok && res.HomepageURL == "" {
			res.HomepageURL = metadataHomepage(homepage)
		}
		if feed, ok := obj["url"].(string); ok && res.GitHubRepo == "" {
			res.GitHubRepo = extractGitHubReleaseRepo(feed)
		}
		if ch, ok := obj["channels"].(map[string]any); ok {
			// Channel maps have no defined order. Conflicting feeds cannot
			// provide one reliable repository for this application.
			var feedRepo string
			for _, v := range ch {
				s, _ := v.(string)
				repo := extractGitHubReleaseRepo(s)
				if repo == "" {
					continue
				}
				if feedRepo != "" && !strings.EqualFold(feedRepo, repo) {
					feedRepo = ""
					break
				}
				feedRepo = repo
			}
			if res.GitHubRepo == "" {
				res.GitHubRepo = feedRepo
			}
		}
		if eps, ok := obj["endpoints"].([]any); ok {
			for _, v := range eps {
				if s, ok := v.(string); ok && res.GitHubRepo == "" {
					res.GitHubRepo = extractGitHubReleaseRepo(s)
				}
			}
		}
		if res.GitHubRepo != "" || res.HomepageURL != "" {
			if res.SourceFile == "" {
				res.SourceFile = filepath.Base(p)
			}
			found = true
		}
	}

	if !found {
		return nil
	}
	return res
}

func matchYAMLField(content, field string) string {
	re := regexp.MustCompile(`(?m)^\s*` + field + `\s*:\s*['"]?([^'"\r\n]+)`)
	m := re.FindStringSubmatch(content)
	if len(m) >= 2 {
		return strings.TrimSpace(m[1])
	}
	return ""
}

// ReadZoneIdentifierURL 读取 NTFS Alternate Data Stream (:Zone.Identifier) 中的来源 URL
func ReadZoneIdentifierURL(filePath string) string {
	raw, err := os.ReadFile(filePath + ":Zone.Identifier")
	if err != nil {
		return ""
	}
	txt := string(raw)
	for _, key := range []string{"ReferrerUrl", "HostUrl"} {
		re := regexp.MustCompile(`(?m)^` + key + `=(.+)$`)
		m := re.FindStringSubmatch(txt)
		if len(m) >= 2 {
			val := strings.TrimSpace(m[1])
			if val != "" && !strings.EqualFold(val, "about:internet") {
				return val
			}
		}
	}
	return ""
}

// SanitizePath 自动对本地路径进行隐私脱敏（剥离当前用户名）
func SanitizePath(p string) string {
	if p == "" {
		return ""
	}
	out := p
	replacements := [][2]string{
		{os.Getenv("LOCALAPPDATA"), "%LOCALAPPDATA%"},
		{os.Getenv("APPDATA"), "%APPDATA%"},
		{os.Getenv("USERPROFILE"), "%USERPROFILE%"},
		{os.Getenv("HOME"), "$HOME"},
		{os.Getenv("ProgramFiles"), "%PROGRAMFILES%"},
		{os.Getenv("ProgramFiles(x86)"), "%PROGRAMFILES(X86)%"},
	}
	for _, pair := range replacements {
		if pair[0] == "" {
			continue
		}
		if len(out) >= len(pair[0]) && strings.EqualFold(out[:len(pair[0])], pair[0]) {
			out = pair[1] + out[len(pair[0]):]
			break
		}
	}
	return out
}
