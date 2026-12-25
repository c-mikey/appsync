package scanner

import (
	"slices"
	"strings"

	"github.com/appsync-project/appsync/internal/model"
)

type knownSourceSpec struct {
	homepageURL string
	githubRepo  string
	publishers  []string
}

// A product name selects a candidate. The installed application's metadata
// must also corroborate that identity before we offer the catalog's links.
var knownOfficialSources = map[string]knownSourceSpec{
	"nodejs":           {homepageURL: "https://nodejs.org/en/download", publishers: []string{"Node.js Foundation", "OpenJS Foundation"}},
	"winrar":           {homepageURL: "https://www.win-rar.com/", publishers: []string{"win.rar GmbH", "Alexander Roshal"}},
	"tailscale":        {homepageURL: "https://tailscale.com/download/windows", publishers: []string{"Tailscale Inc."}},
	"git":              {homepageURL: "https://gitforwindows.org/", githubRepo: "git-for-windows/git", publishers: []string{"The Git Development Community", "Johannes Schindelin"}},
	"visualstudiocode": {homepageURL: "https://code.visualstudio.com/download", publishers: []string{"Microsoft Corporation"}},
	"7zip":             {homepageURL: "https://www.7-zip.org/", publishers: []string{"Igor Pavlov"}},
	"obsidian":         {homepageURL: "https://obsidian.md/", githubRepo: "obsidianmd/obsidian-releases", publishers: []string{"Obsidian", "Dynalist Inc."}},
	"everything":       {homepageURL: "https://www.voidtools.com/", publishers: []string{"voidtools", "David Carpenter"}},
	"notepadplusplus":  {homepageURL: "https://notepad-plus-plus.org/", githubRepo: "notepad-plus-plus/notepad-plus-plus", publishers: []string{"Notepad++ Team", "Don Ho"}},
	"powertoys":        {homepageURL: "https://learn.microsoft.com/windows/powertoys/", githubRepo: "microsoft/PowerToys", publishers: []string{"Microsoft Corporation"}},
	"cloudflared":      {homepageURL: "https://developers.cloudflare.com/cloudflare-one/connections/connect-networks/downloads/", githubRepo: "cloudflare/cloudflared", publishers: []string{"Cloudflare, Inc."}},
	"sip":              {homepageURL: "https://sip.qiaomu.ai/", githubRepo: "joeseesun/sip"},
	"chrome":           {homepageURL: "https://www.google.com/chrome/", publishers: []string{"Google LLC"}},
	"firefox":          {homepageURL: "https://www.mozilla.org/firefox/", publishers: []string{"Mozilla"}},
	"cursor":           {homepageURL: "https://cursor.com/download", publishers: []string{"Anysphere, Inc."}},
	"dockerdesktop":    {homepageURL: "https://www.docker.com/products/docker-desktop/", publishers: []string{"Docker Inc."}},
	"vlc":              {homepageURL: "https://www.videolan.org/vlc/", publishers: []string{"VideoLAN"}},
	"vlcmediaplayer":   {homepageURL: "https://www.videolan.org/vlc/", publishers: []string{"VideoLAN"}},
	"steam":            {homepageURL: "https://store.steampowered.com/about/", publishers: []string{"Valve Corporation"}},
	"wechat":           {homepageURL: "https://weixin.qq.com/", publishers: []string{"腾讯科技(深圳)有限公司", "Tencent Technology (Shenzhen) Company Limited"}},
	"微信":               {homepageURL: "https://weixin.qq.com/", publishers: []string{"腾讯科技(深圳)有限公司", "Tencent Technology (Shenzhen) Company Limited"}},
	"feishu":           {homepageURL: "https://www.feishu.cn/download", publishers: []string{"Beijing Feishu Technology Co., Ltd."}},
	"飞书":               {homepageURL: "https://www.feishu.cn/download", publishers: []string{"Beijing Feishu Technology Co., Ltd."}},
	"百度网盘":             {homepageURL: "https://pan.baidu.com/download", publishers: []string{"北京度友科技有限公司"}},
	"baidunetdisk":     {homepageURL: "https://pan.baidu.com/download", publishers: []string{"北京度友科技有限公司"}},
	"迅雷":               {homepageURL: "https://www.xunlei.com/", publishers: []string{"迅雷网络技术有限公司"}},
	"thunder":          {homepageURL: "https://www.xunlei.com/", publishers: []string{"迅雷网络技术有限公司"}},
	"workbuddy":        {homepageURL: "https://www.workbuddy.cn/", publishers: []string{"Tencent Technology (Shenzhen) Company Limited"}},
	"qoder":            {homepageURL: "https://qoder.com/", publishers: []string{"Qoder"}},
	"antigravity":      {homepageURL: "https://antigravity.google/", publishers: []string{"Google", "Google LLC"}},
}

// ApplyKnownOfficialSource fills available download sources from corroborated
// product metadata. It does not identify the original installation channel.
func ApplyKnownOfficialSource(app model.AppEntry, src *model.SourceInfo) bool {
	if src == nil || app.CustomLocked || strings.HasPrefix(src.ResolvedBy, "manual") ||
		src.Kind == "cloud_share" || src.MSIXFamily != "" || src.WingetID != "" {
		return false
	}
	spec, exists := knownOfficialSources[officialProductKey(app.DisplayName)]
	if !exists {
		return false
	}
	if src.GitHubRepo != "" && !strings.EqualFold(src.GitHubRepo, spec.githubRepo) {
		return false
	}
	matchesPublisher := spec.matchesPublisher(app.Publisher)
	website := publicMetadataURL(src.HomepageURL)
	catalogWebsite := publicMetadataURL(spec.homepageURL)
	// Large publishers have many products on one domain. Require a product-
	// specific URL, a matching registered publisher, or a matching updater repo.
	matchesWebsite := src.ResolvedBy != "builtin_catalog" && website != nil && catalogWebsite != nil &&
		strings.EqualFold(website.Hostname(), catalogWebsite.Hostname()) &&
		(src.ResolvedBy == "registry_url" || src.ResolvedBy == "electron_meta" || src.ResolvedBy == "app_updater_meta") &&
		(catalogWebsite.Path == "/" || catalogWebsite.Path == "" || website.Path == catalogWebsite.Path) &&
		(app.Publisher == "" || matchesPublisher || len(spec.publishers) == 0)
	matchesRepo := src.GitHubRepo != "" && (src.ResolvedBy == "app_updater_meta" || src.ResolvedBy == "electron_meta" || src.ResolvedBy == "registry_url")
	matchesRegistration := app.DiscoverySource == "registry" && matchesPublisher
	matchesSigner := slices.Contains(app.ClueSignals, "verified_product_signer") && spec.matchesPublisher(app.SignerSubject) &&
		officialProductKey(app.PEProductName) == officialProductKey(app.DisplayName)
	if !matchesWebsite && !matchesRepo && !matchesRegistration && !matchesSigner {
		return false
	}
	if src.HomepageURL != "" && !matchesWebsite && !matchesRepo {
		return false
	}

	changed := false
	if src.GitHubRepo == "" && spec.githubRepo != "" {
		src.GitHubRepo = spec.githubRepo
		src.Kind = "github_release"
		src.ResolvedBy = "builtin_catalog"
		src.Confidence = 0.94
		changed = true
	}
	if src.HomepageURL == "" {
		src.HomepageURL = spec.homepageURL
		changed = true
		if src.Kind == "" || src.Kind == "unknown" {
			src.Kind = "official_web"
			src.ResolvedBy = "builtin_catalog"
			src.Confidence = 0.90
		}
	}
	return changed
}

func (spec knownSourceSpec) matchesPublisher(value string) bool {
	key := normalizeKey(value)
	for _, publisher := range spec.publishers {
		if key == normalizeKey(publisher) {
			return true
		}
	}
	return false
}

func officialProductKey(name string) string {
	// CanonicalAppKey drops punctuation for deduplication. Retain the
	// distinction between Windows Notepad and Notepad++ in source matching.
	if strings.Contains(name, "++") && CanonicalAppKey(name) == "notepad" {
		return "notepadplusplus"
	}
	return CanonicalAppKey(name)
}
