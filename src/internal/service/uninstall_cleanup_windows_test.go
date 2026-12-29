//go:build windows

package service

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/scanner"
	"github.com/appsync-project/appsync/internal/uninstaller"
)

func TestUninstallReviewCanWaitForOriginalProgramToDisappear(t *testing.T) {
	root := t.TempDir()
	exe := filepath.Join(root, "example.exe")
	if err := os.WriteFile(exe, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	meta := scanner.LocalAppMeta{AppID: "example", InstallKind: model.InstallKindInstaller, RawExePath: exe}
	s := testService(t)
	for _, result := range []uninstaller.StandardUninstallResult{
		{Skipped: true, ExitCode: 1602}, {ExitCode: 3010}, {ExitCode: 1},
	} {
		s.startCleanupReview(meta, &result)
		if s.cleanup.id != "" {
			t.Fatalf("unconfirmed result opened a cleanup session: %+v", result)
		}
	}
	result := uninstaller.StandardUninstallResult{ReviewPending: true}
	s.startCleanupReview(meta, &result)
	if _, err := s.ScanAppLeftovers(meta.AppID, ""); err == nil {
		t.Fatal("could scan while the original program still existed")
	}
	if err := os.Rename(exe, filepath.Join(root, "moved.exe")); err != nil {
		t.Fatal(err)
	}
	if got, err := s.cleanupMeta(meta.AppID); err != nil || got.RawExePath != exe {
		t.Fatalf("cleanup authorization was lost while waiting for removal: %+v, %v", got, err)
	}
	if _, err := s.consumeUninstallConfirmation(meta.AppID, "", false); err == nil {
		t.Fatal("cleanup review granted permission to start the uninstaller")
	}
}

func TestStandardCleanupRechecksAfterPreviewExpires(t *testing.T) {
	s := testService(t)
	const name = "LifecycleQAExpiredCleanup"
	root := filepath.Join(t.TempDir(), "data", "portable-apps")
	dir := filepath.Join(root, name)
	exe := filepath.Join(dir, name+".exe")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	remaining := filepath.Join(dir, "settings.txt")
	if err := os.WriteFile(remaining, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	meta := scanner.LocalAppMeta{AppID: "removed-fixture", DisplayName: name, InstallKind: model.InstallKindInstaller, RawInstallDir: dir, RawExePath: exe}
	s.localMeta[meta.AppID] = meta
	result := uninstaller.StandardUninstallResult{Success: true}
	s.startCleanupReview(meta, &result)
	if !result.Success {
		t.Fatalf("fixture was not recognized as removed: %+v", result)
	}
	preview := func() uninstaller.LeftoverItem {
		t.Helper()
		res, err := s.ScanAppLeftovers(meta.AppID, "")
		if err != nil {
			t.Fatal(err)
		}
		for _, item := range res.Items {
			if item.Path == dir && item.Kind == uninstaller.LeftoverDir && !item.PreSelected {
				return item
			}
		}
		t.Fatalf("missing unchecked fixture folder in %+v", res.Items)
		return uninstaller.LeftoverItem{}
	}
	old := preview()
	if _, err := s.getMeta(meta.AppID); err == nil {
		t.Fatal("the inventory still marks the uninstalled app as present")
	}
	assertRejectedSelection := func(item uninstaller.LeftoverItem) {
		t.Helper()
		refresh := func() (*model.ScanResult, error) {
			t.Fatal("unauthorized cleanup got past the preview check")
			return nil, nil
		}
		if _, err := s.cleanAppLeftovers(meta.AppID, []uninstaller.LeftoverItem{item}, refresh, nil); err == nil {
			t.Fatal("unauthorized cleanup was accepted")
		}
	}
	s.cleanup.expires = time.Now().Add(-time.Second)
	assertRejectedSelection(old)
	latest := preview()
	if latest.ID == old.ID || !time.Now().Before(s.cleanup.expires) {
		t.Fatal("the recheck did not issue a new preview")
	}
	assertRejectedSelection(old)
	expireDuringRefresh := func() (*model.ScanResult, error) {
		s.cleanup.expires = time.Now().Add(-time.Second)
		return &model.ScanResult{}, nil
	}
	if _, err := s.cleanAppLeftovers(meta.AppID, []uninstaller.LeftoverItem{latest}, expireDuringRefresh, nil); err == nil {
		t.Fatal("cleanup proceeded after the preview expired during inventory refresh")
	}
	old, latest = latest, preview()
	assertRejectedSelection(old)

	if err := os.WriteFile(exe, []byte("new program fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	s.cleanup.expires = time.Now().Add(-time.Second)
	if _, err := s.ScanAppLeftovers(meta.AppID, ""); err == nil || !strings.Contains(err.Error(), "主程序仍存在") {
		t.Fatalf("original path was reinstalled: %v", err)
	}
	assertRejectedSelection(latest)
	if err := os.Remove(exe); err != nil {
		t.Fatal(err)
	}

	replacementRoot := filepath.Join(root, "Replacement")
	if err := os.MkdirAll(replacementRoot, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddPortableDirectory(replacementRoot); err != nil {
		t.Fatal(err)
	}
	writeManagedLifecycleFixture(t, filepath.Join(replacementRoot, name), filepath.Base(exe))
	if _, err := s.ScanAppLeftovers(meta.AppID, ""); err == nil || !strings.Contains(err.Error(), "重新安装") {
		t.Fatalf("new installation elsewhere was treated as removed: %v", err)
	}
	if s.cleanup.preview != nil || time.Now().Before(s.cleanup.expires) {
		t.Fatal("a failed review renewed cleanup authorization")
	}
	if contents, err := os.ReadFile(remaining); err != nil || string(contents) != "fixture" {
		t.Fatalf("rechecking touched remaining files: %q, %v", contents, err)
	}
}

func TestPortableCleanupFailureRequiresFreshReviewForRetry(t *testing.T) {
	s := testService(t)
	root := s.defaultPortableRoot()
	dir := filepath.Join(root, "Example")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(dir, "appsync-cleanup-fixture.exe")
	if err := os.WriteFile(exe, []byte("test portable file"), 0600); err != nil {
		t.Fatal(err)
	}
	note := filepath.Join(dir, "notes.txt")
	if err := os.WriteFile(note, []byte("personal fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	meta := scanner.LocalAppMeta{AppID: "example", InstallKind: model.InstallKindPortable, RawInstallDir: dir, RawExePath: exe}
	s.localMeta[meta.AppID] = meta
	plan := uninstaller.BuildPlan(meta, root)
	target, err := uninstaller.CaptureUninstallTarget(context.Background(), meta, &plan, root)
	if err != nil {
		t.Fatal(err)
	}
	s.cleanup = cleanupSession{id: meta.AppID, meta: meta, portable: true, target: target, expires: time.Now().Add(time.Minute)}
	preview := func() []uninstaller.LeftoverItem {
		t.Helper()
		result, err := s.ScanAppLeftovers(meta.AppID, "")
		if err != nil || len(result.Items) != 1 || result.Items[0].Path != dir || result.Items[0].PreSelected {
			t.Fatalf("expected a fresh unchecked folder: %+v, %v", result, err)
		}
		return result.Items
	}
	refreshInventory := func() (*model.ScanResult, error) { return &model.ScanResult{}, nil }
	first := preview()
	quarantine := filepath.Join(t.TempDir(), "quarantine")
	attempts := 0
	move := func(_ context.Context, _, _ string, items []uninstaller.LeftoverItem, _ []string, confirm func(uninstaller.LeftoverItem) error) uninstaller.CleanResult {
		attempts++
		if len(items) != 1 || items[0].Path != dir {
			t.Fatalf("unexpected move: %+v", items)
		}
		if err := confirm(items[0]); err != nil {
			t.Fatal(err)
		}
		if attempts == 1 {
			return uninstaller.CleanResult{FailedCount: 1}
		}
		if err := os.Rename(items[0].Path, quarantine); err != nil {
			t.Fatal(err)
		}
		return uninstaller.CleanResult{DeletedCount: 1}
	}
	if result, err := s.cleanAppLeftovers(meta.AppID, first, refreshInventory, move); err != nil || result.FailedCount != 1 {
		t.Fatalf("expected first move failure: %+v, %v", result, err)
	}
	if _, err := s.cleanAppLeftovers(meta.AppID, first, refreshInventory, move); err == nil || attempts != 1 {
		t.Fatalf("old selection could be replayed: attempts=%d, %v", attempts, err)
	}
	if contents, err := os.ReadFile(note); err != nil || string(contents) != "personal fixture" {
		t.Fatalf("failed move changed the original files: %q, %v", contents, err)
	}
	latest := preview()
	if first[0].ID == latest[0].ID {
		t.Fatal("retry reused the original preview")
	}
	if result, err := s.cleanAppLeftovers(meta.AppID, latest, refreshInventory, move); err != nil || result.DeletedCount != 1 {
		t.Fatalf("fresh review could not retry: %+v, %v", result, err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("fixture remained at the original path: %v", err)
	}
	if contents, err := os.ReadFile(filepath.Join(quarantine, filepath.Base(note))); err != nil || string(contents) != "personal fixture" {
		t.Fatalf("fixture could not be recovered from quarantine: %q, %v", contents, err)
	}
	if _, err := s.ScanAppLeftovers(meta.AppID, ""); err == nil {
		t.Fatal("a completed cleanup session could be reused")
	}
}
