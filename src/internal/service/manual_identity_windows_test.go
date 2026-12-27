//go:build windows

package service

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/scanner"
	"github.com/appsync-project/appsync/internal/watcher"
)

func TestManualEnrollmentRechecksFileAndMetadata(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "Standalone.exe")
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0700); err != nil {
		t.Fatal(err)
	}
	entry, err := watcher.InspectExeForEnroll(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	rec := watcher.BuildManualRecord(entry, "My Tool")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	rec.EntryDigest = entryDigest(path, info)
	rec.Entry.Source = model.SourceInfo{Kind: "github_release", GitHubRepo: "cached/build", ResolvedBy: "go_buildinfo"}
	rec.Meta.UninstallString = "old-uninstall-command"
	check := func() model.AppEntry {
		t.Helper()
		results := refreshManualEntries(t.Context(), []watcher.ManualEnrollRecord{rec}, nil)
		if len(results) != 1 {
			t.Fatalf("expected one record: %+v", results)
		}
		var scan model.ScanResult
		meta := map[string]scanner.LocalAppMeta{}
		mergeManualRecords(&scan, meta, results, nil)
		if len(scan.Manifest.Apps) != 1 {
			t.Fatal("missing manual record")
		}
		current := scan.Manifest.Apps[0]
		if stale := meta[current.AppID]; stale.UninstallString != "" {
			t.Fatal("reused cached uninstall command")
		}
		return current
	}
	fresh := check()
	if fresh.Source.GitHubRepo != "" || fresh.SourceStatus == model.SourceIdentified || fresh.LocationUnavailable || fresh.DisplayName != "My Tool" {
		t.Fatalf("manual evidence was not refreshed: %+v", fresh)
	}
	data[len(data)-1] ^= 1
	if err := os.WriteFile(path, data, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if changed := check(); changed.ActuallyUsed || !changed.LocationUnavailable {
		t.Fatal("unverified replacement still active")
	}
	if err := os.WriteFile(path, []byte("wrong file type"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := watcher.InspectExeForEnroll(t.Context(), path); err == nil {
		t.Fatal("non-executable accepted")
	}
}

func TestManualRecordCannotPromoteUnrelatedReplacement(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.exe")
	old := model.AppEntry{AppID: "manual", DisplayName: "Old Product", PEProductName: "Old Product", Publisher: "Old Publisher", Source: model.SourceInfo{GitHubRepo: "old/repo", ResolvedBy: "manual_user"}}
	other := model.AppEntry{AppID: "new", DisplayName: "New Product", Publisher: "New Publisher"}
	res := model.ScanResult{Manifest: model.MachineManifest{Apps: []model.AppEntry{other}}}
	meta := map[string]scanner.LocalAppMeta{"new": {RawExePath: path}}
	mergeManualRecords(&res, meta, []watcher.ManualEnrollRecord{{Entry: old, Meta: scanner.LocalAppMeta{RawExePath: path}}}, nil)
	if len(res.Manifest.Apps) != 1 || res.Manifest.Apps[0].ActuallyUsed || hasSource(res.Manifest.Apps[0].Source) {
		t.Fatal("unrelated path replacement inherited shared status/source")
	}
}
