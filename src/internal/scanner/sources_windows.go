//go:build windows

package scanner

import (
	"path/filepath"
	"regexp"
	"strings"
	"unsafe"

	"github.com/appsync-project/appsync/internal/model"
	"golang.org/x/sys/windows"
)

const wingetCommunitySource = "Microsoft.Winget.Source_8wekyb3d8bbwe"

var wingetProductIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9+-]*(\.[A-Za-z0-9][A-Za-z0-9+-]*)+$`)
var wingetSourceIDPattern = regexp.MustCompile(`^[A-Za-z0-9_.{}-]+$`)

func windowsSource(c candidateApp, app model.AppEntry, electron *ElectronPedigree, updater *AppUpdaterPedigree, goModule, fileOrigin string) (model.SourceInfo, []string, []string) {
	if c.MSIXFamily != "" {
		exact := []string{"msix:" + c.MSIXFamily}
		if strings.EqualFold(c.MSIXSignature, "Store") {
			exact = append(exact, "package_signature:store")
		}
		return model.SourceInfo{Kind: "msix", MSIXFamily: c.MSIXFamily, Confidence: .98, ResolvedBy: "msix"}, exact, nil
	}

	source, exact, clues := sourceFromLocalMetadata(electron, updater, c.URLInfo, goModule)
	if publicMetadataURL(fileOrigin) != nil {
		clues = append(clues, "file_download_origin:zone_identifier")
	}
	if ApplyKnownOfficialSource(app, &source) {
		exact = append(exact, "builtin_catalog")
	}

	if pkg, origin, installed := registeredWinGetPortable(c); installed {
		exact = append(exact, "install_channel:winget")
		if strings.EqualFold(origin, wingetCommunitySource) {
			addWinGetDownloadSource(&source, pkg, "winget_registration")
		}
		return source, exact, clues
	}
	if id := corroboratedWinGetPackage(c, app); id != "" {
		addWinGetDownloadSource(&source, id, "winget_catalog")
		exact = append(exact, "winget_catalog_match")
	}
	return source, exact, clues
}

func addWinGetDownloadSource(src *model.SourceInfo, packageID, resolvedBy string) {
	src.WingetID = packageID
	if src.Kind == "" || src.Kind == "unknown" {
		src.Kind = "winget"
		src.ResolvedBy = resolvedBy
		src.Confidence = .95
	}
}

func hasVerifiedCatalogSigner(exePath string, app model.AppEntry) bool {
	key := officialProductKey(app.DisplayName)
	spec, exists := knownOfficialSources[key]
	if !exists || !spec.matchesPublisher(app.SignerSubject) || key != officialProductKey(app.PEProductName) {
		return false
	}
	if app.DiscoverySource == "registry" && spec.matchesPublisher(app.Publisher) {
		return false
	}
	return TrustedWindowsFile(exePath)
}

// TrustedWindowsFile verifies Authenticode using the Windows trust store.
func TrustedWindowsFile(exePath string) bool {
	path, err := windows.UTF16PtrFromString(exePath)
	if err != nil || exePath == "" {
		return false
	}
	file := windows.WinTrustFileInfo{Size: uint32(unsafe.Sizeof(windows.WinTrustFileInfo{})), FilePath: path}
	trust := windows.WinTrustData{
		Size:                            uint32(unsafe.Sizeof(windows.WinTrustData{})),
		UIChoice:                        windows.WTD_UI_NONE,
		RevocationChecks:                windows.WTD_REVOKE_NONE,
		UnionChoice:                     windows.WTD_CHOICE_FILE,
		StateAction:                     windows.WTD_STATEACTION_VERIFY,
		FileOrCatalogOrBlobOrSgnrOrCert: unsafe.Pointer(&file),
		ProvFlags:                       windows.WTD_CACHE_ONLY_URL_RETRIEVAL | windows.WTD_REVOCATION_CHECK_NONE,
	}
	err = windows.WinVerifyTrustEx(windows.InvalidHWND, &windows.WINTRUST_ACTION_GENERIC_VERIFY_V2, &trust)
	trust.StateAction = windows.WTD_STATEACTION_CLOSE
	_ = windows.WinVerifyTrustEx(windows.InvalidHWND, &windows.WINTRUST_ACTION_GENERIC_VERIFY_V2, &trust)
	return err == nil
}

func registeredWinGetPortable(c candidateApp) (packageID, origin string, installed bool) {
	id, src := strings.TrimSpace(c.WinGetPackageID), strings.TrimSpace(c.WinGetSourceID)
	if c.DiscoverySource != "registry" || !wingetProductIDPattern.MatchString(id) || !wingetSourceIDPattern.MatchString(src) {
		return "", "", false
	}
	if !strings.EqualFold(filepath.Base(c.RegKeyPath), id+"_"+src) {
		return "", "", false
	}
	return id, src, true
}

// These product codes come from the Windows Package Manager installer
// manifests. Correlation with a catalog entry establishes availability;
// standalone installers produce the same uninstall records.
func corroboratedWinGetPackage(c candidateApp, app model.AppEntry) string {
	if c.DiscoverySource != "registry" {
		return ""
	}
	key := strings.ToLower(filepath.Base(c.RegKeyPath))
	publisher := normalizeKey(app.Publisher)
	switch officialProductKey(app.DisplayName) {
	case "obsidian":
		if key == "bd400747-f0c1-5638-a859-982036102edf" && (publisher == "obsidian" || publisher == "dynalistinc") {
			return "Obsidian.Obsidian"
		}
	case "winrar":
		if key == "winrar archiver" && publisher == "winrargmbh" {
			return "RARLab.WinRAR"
		}
	case "tailscale":
		if publisher == "tailscaleinc" {
			switch key {
			case "{bbafed89-1b06-4d74-92dc-d0c2512a2b1f}", "{42406a51-4313-5b94-9b0b-cff8e3839333}",
				"{795f9101-3a31-5313-82fc-13cfc9e0fe17}", "{087b80ea-6be6-5b33-9c48-dbd59f8fc1ec}":
				return "Tailscale.Tailscale"
			}
		}
	}
	return ""
}
