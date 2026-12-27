//go:build windows

package scanner

import (
	"context"
	"debug/pe"
	"os"
	"path/filepath"
	"strings"

	"github.com/appsync-project/appsync/internal/model"
)

// InspectManualEntries uses the same evidence rules as the automatic scan.
// A Go module, downloaded file's origin and the signer's name are clues only.
func InspectManualEntries(ctx context.Context, paths []string) map[string]model.AppEntry {
	out := make(map[string]model.AppEntry)
	var files []string
	for _, path := range paths {
		if ctx.Err() != nil {
			return out
		}
		if !filepath.IsAbs(path) || strings.HasPrefix(path, `\\`) || !strings.EqualFold(filepath.Ext(path), ".exe") {
			continue
		}
		real, err := filepath.EvalSymlinks(path)
		if err != nil || strings.HasPrefix(real, `\\`) || IsWindowsInboxPath(real) || !strings.EqualFold(filepath.Ext(real), ".exe") {
			continue
		}
		if st, err := os.Stat(real); err != nil || !st.Mode().IsRegular() {
			continue
		}
		binary, err := pe.Open(real)
		if err != nil {
			continue
		}
		characteristics, header := binary.Characteristics, binary.OptionalHeader
		binary.Close()
		if characteristics&pe.IMAGE_FILE_EXECUTABLE_IMAGE == 0 || characteristics&pe.IMAGE_FILE_DLL != 0 || header == nil {
			continue
		}
		files = append(files, path)
	}
	metadata := batchOfflinePEAndCertInfo(ctx, files)
	for _, path := range files {
		if ctx.Err() != nil {
			break
		}
		m, ok := metadata[windowsPathKey(path)]
		if !ok || isComponentExecutable(path, m) || isUninstallerOrHelper(path, m.ProductName) {
			continue
		}
		name := strings.TrimSpace(m.ProductName)
		if name == "" {
			name = strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
		}
		app := model.AppEntry{
			DisplayName: name, PEProductName: strings.TrimSpace(m.ProductName), ExeName: filepath.Base(path),
			Publisher: strings.TrimSpace(m.CompanyName), SignerSubject: strings.TrimSpace(m.Signer),
			Version: NormalizeVersion(m.ProductVersion), DiscoverySource: "manual_enrolled", InstallKind: model.InstallKindUnknown,
			InstallPath: SanitizePath(filepath.Dir(path)), ActuallyUsed: true, UserState: model.StateTracked, LastSeenAt: model.NowRFC3339(),
		}
		if IsWindowsInboxApp(app) {
			continue
		}
		if LooksLikeInstalledApp(path) {
			app.InstallKind = model.InstallKindInstaller
		}
		app.Source, app.ExactSignals, app.ClueSignals = windowsSource(candidateApp{ExePath: path, DiscoverySource: app.DiscoverySource}, app,
			DetectElectronPedigree(path), DetectAppUpdaterPedigree(path), DetectGoBuildInfo(path), ReadZoneIdentifierURL(path))
		if m.Signer != "" {
			app.ClueSignals = append(app.ClueSignals, "embedded_signer")
		}
		if m.ProductName != "" || m.CompanyName != "" {
			app.ClueSignals = append(app.ClueSignals, "pe_version_info")
		}
		app.SourceStatus, app.PedigreeTier = model.SourceUnresolved, model.Tier3Unknown
		if app.Source.Kind != "unknown" && app.Source.Kind != MetadataWebsiteKind {
			app.SourceStatus, app.PedigreeTier = model.SourceIdentified, model.Tier1Exact
		} else if len(app.ClueSignals) > 0 {
			app.SourceStatus, app.PedigreeTier = model.SourceNeedsAI, model.Tier2Clues
		}
		app.AppID = buildAppID(app.DisplayName, app.Publisher, app.Source)
		ApplyProductCatalog(&app)
		ApplyVerifiedProductPage(&app)
		out[path] = app
	}
	return out
}
