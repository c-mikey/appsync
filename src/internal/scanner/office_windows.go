package scanner

import (
	"path/filepath"
	"strings"

	"github.com/appsync-project/appsync/internal/model"
)

// A shortcut for Word or Excel does not establish the Office edition. Match
// the subscription registration, physical layout and build before suggesting
// the suite's installation page. No component gains uninstall rights.
func applyMicrosoft365Pages(apps []model.AppEntry, meta map[string]LocalAppMeta) {
	products := map[string]string{
		"winword.exe": "microsoftoffice", "excel.exe": "microsoftoffice",
		"powerpnt.exe": "microsoftoffice", "msaccess.exe": "microsoftoffice", "mspub.exe": "microsoftoffice",
		"onenote.exe": "microsoftonenote", "outlook.exe": "microsoftoutlook",
	}
	const publisher = "microsoftcorporation"
	page := model.SourceInfo{Kind: "official_web", HomepageURL: "https://www.microsoft.com/en-us/microsoft-365/download-office", ResolvedBy: "builtin_catalog"}
	for i, suite := range apps {
		reg := meta[suite.AppID]
		if suite.DiscoverySource != "registry" || normalizeKey(suite.Publisher) != publisher ||
			!strings.HasPrefix(strings.ToLower(suite.DisplayName), "microsoft 365 - ") ||
			!strings.HasPrefix(strings.ToLower(filepath.Base(reg.RegKeyPath)), "o365homepremretail - ") ||
			!filepath.IsAbs(reg.RawInstallDir) || !numericVersion.MatchString(suite.Version) || suite.CustomLocked {
			continue
		}
		dir := filepath.Join(reg.RawInstallDir, "root", "Office16")
		for j, app := range apps {
			product, ok := products[strings.ToLower(app.ExeName)]
			m := meta[app.AppID]
			if !ok || app.DiscoverySource != "shortcut" || normalizeKey(app.Publisher) != publisher ||
				normalizeKey(app.SignerSubject) != publisher || normalizeKey(app.PEProductName) != product ||
				windowsPathKey(m.RawExePath) != windowsPathKey(filepath.Join(dir, app.ExeName)) ||
				!sameIdentityValue(comparableVersion(m.ExeVersion), comparableVersion(suite.Version)) {
				continue
			}
			m.SuiteName = suite.DisplayName
			meta[app.AppID] = m
			if canOfferProductPage(apps[i]) {
				apps[i].Source, apps[i].SourceStatus = page, model.SourceIdentified
			}
			if canOfferProductPage(app) {
				apps[j].Source, apps[j].SourceStatus = page, model.SourceIdentified
			}
		}
	}
}
