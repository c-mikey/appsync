package syncer

import (
	"net"
	"net/url"
	"slices"
	"strings"

	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/scanner"
	"github.com/appsync-project/appsync/internal/vault"
)

// WithoutWindowsInboxApps filters old snapshots before sharing or comparing
// them. A legacy manifest can omit the OS, but an explicit non-Windows OS
// takes precedence over Windows package clues.
func WithoutWindowsInboxApps(manifest model.MachineManifest) model.MachineManifest {
	platform := strings.TrimSpace(manifest.OS)
	if platform != "" && !strings.EqualFold(platform, "windows") {
		return manifest
	}
	if slices.ContainsFunc(manifest.Apps, scanner.IsWindowsInboxApp) {
		manifest.Apps = slices.DeleteFunc(slices.Clone(manifest.Apps), scanner.IsWindowsInboxApp)
	}
	return manifest
}

// CompactSnapshot removes observed launcher aliases before sharing discards
// installation paths and discovery evidence. It keeps independently chosen
// sources and locked entries, and leaves the caller's manifest untouched.
func CompactSnapshot(manifest model.MachineManifest) model.MachineManifest {
	manifest = WithoutWindowsInboxApps(manifest)
	platform := fold(manifest.OS)
	windows := platform == "" || platform == "windows"
	unique := make([]model.AppEntry, 0, len(manifest.Apps))
	groups := make(map[string][]int)
	for _, app := range manifest.Apps {
		if app.UserState == model.StateIgnored || !hasInventoryEntry(app) {
			continue
		}
		if !windows || keepsSeparateSource(app) {
			unique = append(unique, app)
			continue
		}
		keys := scanner.SnapshotDuplicateKeys(app)
		index := len(unique)
		for _, key := range keys {
			for _, i := range groups[key] {
				if i < index && scanner.IsDuplicateSnapshotEntry(unique[i], app) {
					index = i
				}
			}
		}
		if index == len(unique) {
			unique = append(unique, app)
		} else if preferSnapshotEntry(app, unique[index]) {
			unique[index] = app
		} else {
			continue
		}
		for _, key := range keys {
			if !slices.Contains(groups[key], index) {
				groups[key] = append(groups[key], index)
			}
		}
	}
	manifest.Apps = unique
	return manifest
}

func keepsSeparateSource(app model.AppEntry) bool {
	return app.CustomLocked || strings.HasPrefix(fold(app.Source.ResolvedBy), "manual")
}

func preferSnapshotEntry(app, prior model.AppEntry) bool {
	registered, priorRegistered := app.DiscoverySource == "registry", prior.DiscoverySource == "registry"
	if registered != priorRegistered {
		return registered
	}
	return app.InstallKind == model.InstallKindInstaller && prior.InstallKind != model.InstallKindInstaller
}

// ShareableManifest copies the fields needed for comparing and reinstalling apps.
func ShareableManifest(manifest model.MachineManifest) model.MachineManifest {
	out := CompactSnapshot(manifest)
	for i, app := range out.Apps {
		src := &app.Source
		if scanner.SourceReviewRequired(app) {
			*src = model.SourceInfo{Kind: "unknown", ResolvedBy: "review_required"}
		}
		provenance := strings.ToLower(strings.TrimSpace(src.ResolvedBy))
		manual := provenance == "manual" || provenance == "manual_user"
		unconfirmed := strings.HasPrefix(provenance, "ai")
		private := src.ShareCode != "" || src.Kind == "cloud_share" || provenance == "watcher_event"
		if src.WingetID != "" && !strings.HasPrefix(strings.ToLower(src.WingetID), "brew:") {
			switch {
			case manual || unconfirmed || provenance == "winget_registration":
				// A user-selected source and a recorded installation each carry
				// their own provenance. An AI suggestion remains unconfirmed.
			case private:
				src.WingetID = ""
			case !app.CustomLocked && slices.Contains(app.ExactSignals, "install_channel:winget"):
				provenance = "winget_registration"
			case provenance == "product_catalog" || provenance == "winget_catalog" ||
				(!app.CustomLocked && slices.Contains(app.ExactSignals, "winget_catalog_match")):
				if !app.CustomLocked {
					// Identify the product independently of a potentially stale
					// package claim, then check that both point to the same rule.
					identity := app
					identity.Source.WingetID = ""
					pkg, matched := scanner.WindowsCatalogProduct(identity)
					_, knownPackage := scanner.WindowsCatalogByID(src.WingetID)
					switch {
					case matched && strings.EqualFold(pkg.ID, src.WingetID):
						src.WingetID = pkg.ID
					case matched || knownPackage || provenance == "product_catalog":
						src.WingetID = ""
						if provenance == "product_catalog" || provenance == "winget_catalog" {
							provenance = ""
						}
					}
				}
				if src.WingetID != "" && provenance != "product_catalog" {
					provenance = "winget_catalog"
				}
			default:
				src.WingetID = ""
			}
		}
		if src.Kind == "msix" && provenance == "msix" && slices.Contains(app.ExactSignals, "package_signature:store") &&
			scanner.StoreListingURI(app) != "" {
			provenance = "msix_store"
		}
		app.InstallPath = ""
		app.BackupAsset = vault.SharedReference(app.BackupAsset)
		app.Usage = model.UsageSignals{}
		app.DiscoverySource = ""
		app.LastSeenAt = ""
		app.ExactSignals = nil
		app.ClueSignals = nil
		src.Notes, src.ShareCode = "", ""
		if private {
			src.DownloadPageURL, src.HomepageURL = "", ""
		}
		src.ResolvedBy = provenance
		if !private {
			scanner.NormalizeLegacyWebsiteSource(&app)
		}
		// Keep the provenance required by the installer confirmation gate.
		switch {
		case unconfirmed:
			provenance = "ai_unconfirmed"
			if app.SourceStatus == model.SourceIdentified {
				app.SourceStatus, app.PedigreeTier = model.SourceNeedsAI, model.Tier2Clues
			}
		case manual:
			provenance = "manual_user"
		case private && src.GitHubRepo == "" && src.WingetID == "" && src.MSIXFamily == "":
			provenance = "watcher_event"
		case provenance == "go_buildinfo" || provenance == "zone_id":
			// Keep the evidence label so an old source clue stays recognizable.
			if src.GitHubRepo != "" {
				app.SourceStatus, app.PedigreeTier = model.SourceNeedsAI, model.Tier2Clues
			}
		case !slices.Contains([]string{"review_required", "winget_catalog", "winget_registration", "product_catalog", "registry_url", "builtin_catalog", "known_source", "app_updater_meta", "electron_meta", "msix", "msix_store", "mas_receipt", "homebrew_cask"}, provenance):
			provenance = ""
		}
		if src.WingetID == "" && provenance == "product_catalog" {
			provenance = ""
		}
		src.ResolvedBy = provenance
		src.DownloadPageURL = shareableWebURL(src.DownloadPageURL)
		src.HomepageURL = shareableWebURL(src.HomepageURL)
		if src.Kind == "winget" && src.WingetID == "" && src.GitHubRepo != "" {
			src.Kind = "github_release"
		}
		if src.GitHubRepo == "" && src.WingetID == "" && src.MSIXFamily == "" {
			if src.DownloadPageURL == "" && src.HomepageURL == "" {
				*src = model.SourceInfo{Kind: "unknown", ResolvedBy: provenance}
				app.SourceStatus, app.PedigreeTier = model.SourceUnresolved, model.Tier3Unknown
			} else if src.Kind == "winget" || src.Kind == "github_release" || src.Kind == "cloud_share" {
				src.Kind = "official_web"
			}
		}
		out.Apps[i] = app
	}
	return out
}

func shareableWebURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || scanner.IsMachineUpdaterURL(raw) {
		return ""
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	// A publisher's page should be a public DNS name. Never copy local
	// service addresses, numeric hosts or private-network suffixes to a peer.
	if !strings.Contains(host, ".") || net.ParseIP(host) != nil || strings.ContainsAny(host, ":%") ||
		u.Port() != "" && u.Port() != "443" {
		return ""
	}
	tld := host[strings.LastIndexByte(host, '.')+1:]
	if tld == "" || strings.Trim(tld, "0123456789") == "" || strings.HasPrefix(tld, "0x") {
		return ""
	}
	for _, suffix := range []string{"localhost", "local", "lan", "internal", "intranet", "home", "home.arpa", "corp", "localdomain", "private", "ts.net"} {
		if host == suffix || strings.HasSuffix(host, "."+suffix) {
			return ""
		}
	}
	// These static public product pages share cloud hosts or use a hash route.
	switch u.String() {
	case "https://pan.baidu.com/download", "https://music.163.com/#/download",
		"https://www.yynote.cn/#download", "https://www.quark.cn/", "https://www.google.com/chrome/":
		return u.String()
	}
	if u.Fragment != "" {
		return ""
	}
	for _, suffix := range []string{"baidu.com", "quark.cn", "aliyundrive.com", "alipan.com", "lanzou.com", "lanzoui.com", "lanzoux.com", "123pan.com", "weiyun.com", "uc.cn", "115.com", "dropbox.com", "1drv.ms", "mega.nz", "google.com"} {
		if host == suffix || strings.HasSuffix(host, "."+suffix) {
			return ""
		}
	}
	return u.String()
}
