package scanner

import (
	"slices"
	"strings"

	"github.com/appsync-project/appsync/internal/model"
)

// Product IDs from Microsoft's display catalog, looked up by complete
// PackageFamilyName (including the publisher ID). A listing does not prove
// the original installation channel, availability, price, or access to a
// particular version. Never derive these IDs from a display name.
var storeProductIDs = map[string]string{
	"openai.codex_2p2nqsd0c76g0":                         "9PLM9XGG6VKS",
	"openai.chatgpt-desktop_2p2nqsd0c76g0":               "9NT1R1C2HH7J",
	"microsoft.outlookforwindows_8wekyb3d8bbwe":          "9NRX63209R7B",
	"microsoft.windowsterminal_8wekyb3d8bbwe":            "9N0DX20HK701",
	"microsoft.microsoftpcmanager_8wekyb3d8bbwe":         "9PM860492SZD",
	"nvidiacorp.nvidiacontrolpanel_56jybvy8sckqj":        "9NF8H0H7WMLT",
	"facebook.muse_8xx8rvfyw5nnt":                        "9PPFK9B2FP5M",
	"spotifyab.spotifymusic_zpdnekdrzrea0":               "9NCBCSZSJRSB",
	"appleinc.icloud_nzyj5cx40ttqa":                      "9PKTQ5699M62",
	"appleinc.itunes_nzyj5cx40ttqa":                      "9PB2MZ1ZMB1S",
	"5319275a.whatsappdesktop_cv1g1gvanyjgm":             "9NKSQGP7F2NH",
	"telegrammessengerllp.telegramdesktop_t4vj0pshhgkwm": "9NZTWSQNTD0S",
}

// RetiredStoreReason identifies discontinued packages by full identity only.
func RetiredStoreReason(app model.AppEntry) string {
	if app.InstallKind != model.InstallKindMSIX || app.Source.Kind != "msix" ||
		!strings.EqualFold(app.AppID, "msix."+app.Source.MSIXFamily) {
		return ""
	}
	switch strings.ToLower(app.Source.MSIXFamily) {
	case "microsoft.skypeapp_kzf8qxf38zg5c":
		return "Skype 已停止服务，无法重新安装使用。如需通话，请在 Microsoft Store 中查看 Microsoft Teams。"
	case "microsoft.office.onenote_8wekyb3d8bbwe":
		return "此版 OneNote for Windows 10 已停止支持。请在 Microsoft Store 中查找新版 OneNote。"
	}
	return ""
}

// StoreListingURI constructs a product detail link, never an install command.
// Windows 10/11 also support a PFN as a fallback for Store-signed packages.
// https://learn.microsoft.com/windows/apps/develop/launch/launch-store-app
func StoreListingURI(app model.AppEntry) string {
	src := app.Source
	family := strings.ToLower(src.MSIXFamily)
	if app.CustomLocked || app.LocationUnavailable || app.InstallKind != model.InstallKindMSIX ||
		src.Kind != "msix" || (src.ResolvedBy != "msix" && src.ResolvedBy != "msix_store") ||
		!msixFamilyPattern.MatchString(family) || !strings.EqualFold(app.AppID, "msix."+family) ||
		IsWindowsInboxFamily(family) || src.GitHubRepo != "" || src.WingetID != "" || src.ShareCode != "" ||
		src.HomepageURL != "" || src.DownloadPageURL != "" {
		return ""
	}
	for _, ch := range src.MSIXFamily {
		if ch > 127 {
			return ""
		}
	}
	if RetiredStoreReason(app) != "" {
		return ""
	}
	if id := storeProductIDs[family]; id != "" {
		return "ms-windows-store://pdp/?ProductId=" + id
	}
	if src.ResolvedBy == "msix_store" || slices.Contains(app.ExactSignals, "package_signature:store") {
		return "ms-windows-store://pdp/?PFN=" + src.MSIXFamily
	}
	return ""
}
