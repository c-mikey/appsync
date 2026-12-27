package updater

import (
	"context"
	"fmt"
	"net/url"
	"testing"

	"github.com/appsync-project/appsync/internal/model"
)

func TestCompareSemver(t *testing.T) {
	if CompareSemver("v1.8.4", "1.8.3") <= 0 {
		t.Fatal("expected v1.8.4 > 1.8.3")
	}
	if CompareSemver("1.10.0", "1.9.9") <= 0 {
		t.Fatal("expected 1.10.0 > 1.9.9")
	}
	if CompareSemver("2.0.0", "2.0.0") != 0 {
		t.Fatal("expected equal versions")
	}
}

func TestLocalUpdateChannelUsesVerifiedSources(t *testing.T) {
	app := model.AppEntry{
		InstallKind: model.InstallKindInstaller, Version: "1.2.3", SourceStatus: model.SourceIdentified,
		Source:       model.SourceInfo{GitHubRepo: "example/project", WingetID: "Example.Project", ResolvedBy: "builtin_catalog"},
		ExactSignals: []string{"winget_catalog_match"},
	}
	for _, tc := range []struct {
		name, want string
		windows    bool
		mutate     func(*model.AppEntry)
	}{
		{"GitHub preferred despite no usage signal", "github_release", true, func(app *model.AppEntry) {}},
		{"verified product fallback", "github_release", true, func(app *model.AppEntry) { app.Source.ResolvedBy = "known_source" }},
		{"WinGet catalog evidence", "winget", true, func(app *model.AppEntry) { app.Source.GitHubRepo = "" }},
		{"WinGet only on Windows", "", false, func(app *model.AppEntry) { app.Source.GitHubRepo = "" }},
		{"unverified WinGet ID", "", true, func(app *model.AppEntry) { app.Source.GitHubRepo, app.ExactSignals = "", nil }},
		{"AI link", "", true, func(app *model.AppEntry) { app.Source.ResolvedBy = "ai_engine" }},
		{"registration link alone", "", true, func(app *model.AppEntry) {
			app.Source.ResolvedBy, app.Source.WingetID = "registry_url", ""
		}},
		{"unconfirmed metadata", "", true, func(app *model.AppEntry) { app.Source.Kind = "metadata_web" }},
		{"conflicting feeds", "", true, func(app *model.AppEntry) { app.ClueSignals = []string{"conflicting_updater_repositories"} }},
		{"locked", "", true, func(app *model.AppEntry) { app.CustomLocked = true }},
		{"ignored", "", true, func(app *model.AppEntry) { app.UserState = model.StateIgnored }},
		{"unavailable", "", true, func(app *model.AppEntry) { app.LocationUnavailable = true }},
		{"standalone portable with WinGet catalog", "", true, func(app *model.AppEntry) {
			app.InstallKind, app.Source.GitHubRepo = model.InstallKindPortable, ""
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			candidate := app
			tc.mutate(&candidate)
			if got := localUpdateChannel(candidate, tc.windows); got != tc.want {
				t.Fatalf("channel = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestCancelledUpdateCheckReportsAllEligibleApps(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var apps []model.AppEntry
	for i := 0; i < 25; i++ {
		apps = append(apps, model.AppEntry{AppID: fmt.Sprint(i), InstallKind: model.InstallKindInstaller, Version: "1.0.0",
			SourceStatus: model.SourceIdentified, Source: model.SourceInfo{GitHubRepo: "example/project", ResolvedBy: "known_source"}})
	}
	result := CheckUpdates(ctx, apps, "", nil)
	if result.CheckedCount != len(apps) || result.UpdatesFound != 0 {
		t.Fatal("an interrupted update check hid a result")
	}
	for _, app := range apps {
		row := result.Results[app.AppID]
		if !row.Failed || row.HasUpdate || row.Message == "" {
			t.Fatal("queued update misreported", row)
		}
	}
}

func TestPublishedUpdatePageBelongsToConfirmedRepository(t *testing.T) {
	for _, tc := range []struct {
		page string
		want bool
	}{
		{"https://github.com/OBSIDIanmd/obsidian-releases/releases/tag/v1.16.2", true},
		{"https://github.com/fork/obsidian-releases/releases/tag/v1.16.2", false},
		{"https://other.example/obsidianmd/obsidian-releases/releases/tag/v1.16.2", false},
		{"https://github.com/obsidianmd/obsidian-releases/releases/tag/v1.16.3", false},
	} {
		page, err := url.Parse(tc.page)
		if err != nil {
			t.Fatal(err)
		}
		if matchesGitHubReleasePage(page, "obsidianmd/obsidian-releases", "v1.16.2") != tc.want {
			t.Fatalf("unexpected result for %s", tc.page)
		}
	}
}
