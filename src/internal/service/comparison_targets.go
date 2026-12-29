package service

import (
	"regexp"
	"slices"
	"strings"

	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/scanner"
)

var (
	feishuLauncherVersion = regexp.MustCompile(`^([0-9]+\.[0-9]+)\.[0-9]+$`)
	feishuPayloadVersion  = regexp.MustCompile(`^([0-9]+\.[0-9]+)\.0\.[0-9]+$`)
)

// Older Windows snapshots can record the Feishu payload as an unclassified
// application alongside its installer registration. Only prefer the launcher
// when there is a single corroborated pair from the same release series.
func compactLegacyFeishuRecommendation(apps []model.AppEntry) []model.AppEntry {
	const packageID = "ByteDance.Feishu"
	launcher, payload := -1, -1
	for i, app := range apps {
		if !strings.EqualFold(app.Source.WingetID, packageID) {
			continue
		}
		product, verified := scanner.WindowsCatalogProduct(app)
		if !verified || product.ID != packageID || app.Source.ResolvedBy != "product_catalog" ||
			app.InstallPath != "" || app.DiscoverySource != "" || app.BackupAsset != nil ||
			app.PortableShareAvailable || !strings.EqualFold(app.SignerSubject, "Feishu Ltd.") {
			return apps
		}
		switch {
		case launcher < 0 && app.InstallKind == model.InstallKindInstaller && strings.EqualFold(app.PEProductName, "Feishu Launcher"):
			launcher = i
		case payload < 0 && app.InstallKind == model.InstallKindUnknown && strings.EqualFold(app.PEProductName, "Feishu"):
			payload = i
		default:
			return apps
		}
	}
	if launcher < 0 || payload < 0 {
		return apps
	}
	installed := feishuLauncherVersion.FindStringSubmatch(apps[launcher].Version)
	component := feishuPayloadVersion.FindStringSubmatch(apps[payload].Version)
	if installed == nil || component == nil || installed[1] != component[1] {
		return apps
	}
	return slices.Delete(apps, payload, payload+1)
}

// The local WinGet client and the public manifest can install the same
// package. Keep unresolved records visible and require a corrected inventory
// before either record can be reviewed as an automatic installation.
func blockConflictingWinGetTargets(items []model.DiffItem) {
	const reason = "对方清单中的多条记录指向同一个 WinGet 安装包，请在对方电脑核对后刷新清单。"
	firstByPackage := make(map[string]int)
	for i := range items {
		item := &items[i]
		if (item.InstallChannel != "winget" && item.InstallChannel != "winget_manifest") || !eligibleItem(*item) {
			continue
		}
		id := strings.ToLower(strings.TrimSpace(item.RemoteApp.Source.WingetID))
		if id == "" {
			continue
		}
		if first, conflict := firstByPackage[id]; conflict {
			items[first].InstallBlockedReason = reason
			item.InstallBlockedReason = reason
		} else {
			firstByPackage[id] = i
		}
	}
}
