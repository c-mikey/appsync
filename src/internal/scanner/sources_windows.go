//go:build windows

package scanner

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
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
	app.ClueSignals = append(append([]string(nil), app.ClueSignals...), clues...)
	if registeredInputMethod(c, app, source) {
		// An input method can be a set of services without a standalone
		// launcher. Offer only the product page, never a helper executable.
		source = model.SourceInfo{Kind: "official_web", HomepageURL: "https://shurufa.doubao.com/", Confidence: .90, ResolvedBy: "builtin_catalog"}
		exact = append(exact, "builtin_catalog")
	} else if ApplyKnownOfficialSource(app, &source) {
		exact = append(exact, "builtin_catalog")
	}

	if pkg, origin, installed := registeredWinGetPortable(c); installed {
		exact = append(exact, "install_channel:winget")
		if strings.EqualFold(origin, wingetCommunitySource) {
			addWinGetDownloadSource(&source, pkg, "winget_registration")
		}
		return source, exact, clues
	}
	if SourceReviewRequired(app) {
		return source, exact, clues
	}
	if id := corroboratedWinGetPackage(c, app); id != "" {
		addWinGetDownloadSource(&source, id, "winget_catalog")
		exact = append(exact, "winget_catalog_match")
	}
	return source, exact, clues
}

func registeredInputMethod(c candidateApp, app model.AppEntry, source model.SourceInfo) bool {
	const key = `HKLM\SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\{D9B2B61B-E2A4-473A-9BE5-4081E2FBA1C4}_is1`
	return c.DiscoverySource == "registry" && c.InstallKind == model.InstallKindInstaller &&
		c.ExePath == "" && app.DisplayName == "豆包输入法" && c.Name == app.DisplayName &&
		c.Publisher == "Beijing Chuntian Zhiyun Technology Co., Ltd." && app.Publisher == c.Publisher &&
		strings.EqualFold(c.RegKeyPath, key) && strings.EqualFold(filepath.Base(filepath.Clean(c.InstallLocation)), "DoubaoIME") &&
		filepath.IsAbs(c.InstallLocation) && strings.EqualFold(filepath.Clean(c.DisplayIcon), filepath.Join(c.InstallLocation, "doubao_logo.ico")) &&
		source.Kind == "unknown" && source.ResolvedBy == "" && c.URLInfo == "" && c.WinGetPackageID == "" &&
		!SourceReviewRequired(app)
}

func addWinGetDownloadSource(src *model.SourceInfo, packageID, resolvedBy string) {
	if src.Kind == MetadataWebsiteKind {
		*src = model.SourceInfo{Kind: "unknown"}
	}
	src.WingetID = packageID
	if src.Kind == "" || src.Kind == "unknown" {
		src.Kind = "winget"
		src.ResolvedBy = resolvedBy
		src.Confidence = .95
	}
}

func (c candidateApp) displayName(pe peMeta) string {
	if (c.DiscoverySource == "muicache" || c.DiscoverySource == "portable_dir") && strings.TrimSpace(pe.ProductName) != "" {
		return pe.ProductName
	}
	return c.Name
}

// Verify native results while the fallback process reads language-specific
// resources. Keep the two maps separate until both readers have finished.
// Only one pool calls WinVerifyTrust at a time, even on a mixed batch.
func verifyDesktopMetadata(ctx context.Context, candidates []candidateApp, native map[string]peMeta, fallback []string,
	readFallback func(context.Context, []string) map[string]peMeta, verify func(string) bool,
) (map[string]peMeta, []bool) {
	if len(fallback) == 0 {
		return native, verifyCatalogSigners(ctx, candidates, native, verify)
	}
	var additional map[string]peMeta
	var wg sync.WaitGroup
	wg.Go(func() { additional = readFallback(ctx, fallback) })
	verified := verifyCatalogSigners(ctx, candidates, native, verify)
	wg.Wait()
	if len(additional) > 0 {
		for i, ok := range verifyCatalogSigners(ctx, candidates, additional, verify) {
			verified[i] = verified[i] || ok
		}
		maps.Copy(native, additional)
	}
	return native, verified
}

// WinVerifyTrust reads the executable. Bound concurrent reads, and only share
// a result between eligible entries for the exact same file in this scan.
func verifyCatalogSigners(ctx context.Context, candidates []candidateApp, peMap map[string]peMeta, verify func(string) bool) []bool {
	verified := make([]bool, len(candidates))
	checks := make(map[string][]int)
	for i, c := range candidates {
		if c.ExePath == "" {
			continue
		}
		pe, found := peMap[windowsPathKey(c.ExePath)]
		if !found {
			continue
		}
		key := officialProductKey(c.displayName(pe))
		spec, exists := knownOfficialSources[key]
		if !exists || !spec.matchesPublisher(pe.Signer) || key != officialProductKey(pe.ProductName) ||
			(c.DiscoverySource == "registry" && spec.matchesPublisher(c.Publisher)) {
			continue
		}
		checks[c.ExePath] = append(checks[c.ExePath], i)
	}
	const limit = 3
	paths := make([]string, 0, len(checks))
	sizes := make(map[string]int64, len(checks))
	for path := range checks {
		paths = append(paths, path)
		if len(checks) > limit {
			if info, err := os.Stat(path); err == nil {
				sizes[path] = info.Size()
			}
		}
	}
	// Start the largest executables first so a single late read does not
	// dominate the latency of the entire inventory.
	sort.Slice(paths, func(i, j int) bool { return sizes[paths[i]] > sizes[paths[j]] })
	var wg sync.WaitGroup
	slots := make(chan struct{}, limit)
	for _, path := range paths {
		if ctx.Err() != nil {
			break
		}
		indexes := checks[path]
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			if ctx.Err() == nil && verify(path) {
				for _, i := range indexes {
					verified[i] = true
				}
			}
		})
	}
	wg.Wait()
	return verified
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
