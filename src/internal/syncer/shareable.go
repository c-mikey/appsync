package syncer

import (
	"net/url"
	"strings"

	"github.com/appsync-project/appsync/internal/model"
)

// ShareableManifest copies the fields needed for comparing and reinstalling apps.
func ShareableManifest(manifest model.MachineManifest) model.MachineManifest {
	out := manifest
	out.Apps = make([]model.AppEntry, 0, len(manifest.Apps))
	for _, app := range manifest.Apps {
		if app.UserState == model.StateIgnored || app.LocationUnavailable {
			continue
		}
		app.InstallPath = ""
		app.Usage = model.UsageSignals{}
		app.DiscoverySource = ""
		app.LastSeenAt = ""
		app.ExactSignals = nil
		app.ClueSignals = nil
		app.Source.Notes = ""
		if app.Source.ShareCode != "" || app.Source.Kind == "cloud_share" || app.Source.ResolvedBy == "watcher_event" {
			app.Source.DownloadPageURL = ""
			app.Source.HomepageURL = ""
		}
		app.Source.ShareCode = ""
		// Keep the provenance required by the installer confirmation gate.
		provenance := strings.ToLower(strings.TrimSpace(app.Source.ResolvedBy))
		if strings.HasPrefix(provenance, "ai_") || strings.HasPrefix(provenance, "ai:") {
			app.Source.ResolvedBy = "ai_unconfirmed"
		} else if provenance != "manual_user" {
			app.Source.ResolvedBy = ""
		}
		app.Source.DownloadPageURL = shareableWebURL(app.Source.DownloadPageURL)
		app.Source.HomepageURL = shareableWebURL(app.Source.HomepageURL)
		if app.Source.GitHubRepo == "" && app.Source.WingetID == "" && app.Source.MSIXFamily == "" &&
			app.Source.DownloadPageURL == "" && app.Source.HomepageURL == "" {
			app.Source = model.SourceInfo{Kind: "unknown", ResolvedBy: app.Source.ResolvedBy}
			app.SourceStatus = model.SourceUnresolved
		}
		out.Apps = append(out.Apps, app)
	}
	return out
}

func shareableWebURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	for _, suffix := range []string{"baidu.com", "quark.cn", "aliyundrive.com", "alipan.com", "lanzou.com", "lanzoui.com", "lanzoux.com", "123pan.com", "weiyun.com", "uc.cn", "115.com", "dropbox.com", "1drv.ms", "mega.nz", "google.com"} {
		if host == suffix || strings.HasSuffix(host, "."+suffix) {
			return ""
		}
	}
	return u.String()
}
