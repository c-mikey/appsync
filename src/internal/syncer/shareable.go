package syncer

import (
	"net/url"
	"slices"
	"strings"

	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/scanner"
)

// ShareableManifest copies the fields needed for comparing and reinstalling apps.
func ShareableManifest(manifest model.MachineManifest) model.MachineManifest {
	out := manifest
	out.Apps = make([]model.AppEntry, 0, len(manifest.Apps))
	for _, app := range manifest.Apps {
		if app.UserState == model.StateIgnored || app.LocationUnavailable || scanner.IsRegistrationOnly(app) {
			continue
		}
		src := &app.Source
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
		app.InstallPath = ""
		app.Usage = model.UsageSignals{}
		app.DiscoverySource = ""
		app.LastSeenAt = ""
		app.ExactSignals = nil
		app.ClueSignals = nil
		src.Notes, src.ShareCode = "", ""
		if private {
			src.DownloadPageURL, src.HomepageURL = "", ""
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
		case !slices.Contains([]string{"winget_catalog", "winget_registration", "product_catalog", "registry_url", "builtin_catalog", "known_source", "app_updater_meta", "electron_meta", "msix", "mas_receipt", "homebrew_cask"}, provenance):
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
		out.Apps = append(out.Apps, app)
	}
	return out
}

func shareableWebURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || scanner.IsMachineUpdaterURL(raw) {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	// These static public product pages share cloud hosts or use a hash route.
	switch u.String() {
	case "https://pan.baidu.com/download", "https://music.163.com/#/download",
		"https://www.yynote.cn/#download", "https://www.quark.cn/":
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
