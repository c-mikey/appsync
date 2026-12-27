package scanner

import (
	"regexp"
	"strings"

	"github.com/appsync-project/appsync/internal/model"
)

var msixFamilyPattern = regexp.MustCompile(`^[a-z0-9.-]{3,50}_[a-z0-9]{13}$`)

// Some Windows inbox apps are removable and signed by the Store. Identify
// those products by their full package family, including the publisher ID.
// The same list is used before manifest extraction and for old snapshots.
const windowsInboxFamilies = `
microsoft.desktopappinstaller_8wekyb3d8bbwe
microsoft.sechealthui_8wekyb3d8bbwe
microsoft.storepurchaseapp_8wekyb3d8bbwe
microsoft.windowsstore_8wekyb3d8bbwe

microsoft.549981c3f5f10_8wekyb3d8bbwe
microsoft.bingweather_8wekyb3d8bbwe
microsoft.gethelp_8wekyb3d8bbwe
microsoft.getstarted_8wekyb3d8bbwe
microsoft.microsoft3dviewer_8wekyb3d8bbwe
microsoft.microsoftsolitairecollection_8wekyb3d8bbwe
microsoft.microsoftstickynotes_8wekyb3d8bbwe
microsoft.mixedreality.portal_8wekyb3d8bbwe
microsoft.mspaint_8wekyb3d8bbwe
microsoft.paint_8wekyb3d8bbwe
microsoft.screensketch_8wekyb3d8bbwe
microsoft.windows.photos_8wekyb3d8bbwe
microsoft.windowsalarms_8wekyb3d8bbwe
microsoft.windowscalculator_8wekyb3d8bbwe
microsoft.windowscamera_8wekyb3d8bbwe
microsoft.windowscommunicationsapps_8wekyb3d8bbwe
microsoft.windowsfeedbackhub_8wekyb3d8bbwe
microsoft.windowsmaps_8wekyb3d8bbwe
microsoft.windowsnotepad_8wekyb3d8bbwe
microsoft.windowssoundrecorder_8wekyb3d8bbwe
microsoftcorporationii.quickassist_8wekyb3d8bbwe
microsoft.xboxapp_8wekyb3d8bbwe
microsoft.xboxgamingoverlay_8wekyb3d8bbwe
microsoft.yourphone_8wekyb3d8bbwe
microsoft.zunemusic_8wekyb3d8bbwe
microsoft.zunevideo_8wekyb3d8bbwe
`

var inboxFamilies = func() map[string]bool {
	families := make(map[string]bool)
	for _, family := range strings.Fields(windowsInboxFamilies) {
		families[family] = true
	}
	return families
}()

// IsWindowsInboxFamily matches a package family, never a localized display name.
func IsWindowsInboxFamily(family string) bool {
	return inboxFamilies[strings.ToLower(strings.TrimSpace(family))]
}

// WindowsPackageFamily recovers the inventory identity independently of any
// user-selected download source that may have replaced the package fields.
func WindowsPackageFamily(app model.AppEntry) string {
	if id, ok := strings.CutPrefix(strings.ToLower(strings.TrimSpace(app.AppID)), "msix."); ok && msixFamilyPattern.MatchString(id) {
		return id
	}
	family := strings.ToLower(strings.TrimSpace(app.Source.MSIXFamily))
	if (app.InstallKind == model.InstallKindMSIX || app.DiscoverySource == "msix") && msixFamilyPattern.MatchString(family) {
		return family
	}
	return ""
}

// IsWindowsInboxApp also handles older snapshots where a source override
// replaced the package metadata but left the original inventory ID intact.
func IsWindowsInboxApp(app model.AppEntry) bool {
	if IsWindowsInboxFamily(app.Source.MSIXFamily) {
		return true
	}
	id := strings.ToLower(strings.TrimSpace(app.AppID))
	family, ok := strings.CutPrefix(id, "msix.")
	return (ok && IsWindowsInboxFamily(family)) || isWindowsComponent(app.Publisher, app.PEProductName, app.ExeName)
}

// Classic Windows executables can also live outside the Windows directory.
// Only use the product metadata in combination with its publisher.
func isWindowsComponent(publisher, product, exe string) bool {
	if product == "" || normalizeKey(publisher) != "microsoftcorporation" {
		return false
	}
	switch normalizeKey(product) {
	case "microsoftwindowsoperatingsystem", "microsoftwindows操作系统":
		return true
	case "internetexplorer":
		return strings.EqualFold(exe, "iexplore.exe")
	case "windowsmediaplayer":
		return strings.EqualFold(exe, "wmplayer.exe")
	case "wordpad":
		return strings.EqualFold(exe, "wordpad.exe")
	}
	return false
}
