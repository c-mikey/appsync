package service

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/scanner"
	"github.com/appsync-project/appsync/internal/watcher"
)

// Re-read standalone programs in one batch. Entries already found by the
// automatic scanner use its live metadata and never import cached guesses.
func refreshManualEntries(ctx context.Context, records []watcher.ManualEnrollRecord, scanned map[string]scanner.LocalAppMeta) []watcher.ManualEnrollRecord {
	if len(records) == 0 {
		return nil
	}
	seen := map[string]bool{}
	for _, m := range scanned {
		seen[localPathKey(m.RawExePath)] = true
		if runtime.GOOS == "darwin" {
			seen[localPathKey(m.RawInstallDir)] = true
		}
	}
	var paths []string
	for _, rec := range records {
		if path := rec.Meta.RawExePath; path != "" && !seen[localPathKey(path)] {
			paths = append(paths, path)
		}
	}
	live := scanner.InspectManualEntries(ctx, paths)
	out := make([]watcher.ManualEnrollRecord, 0, len(records))
	for _, rec := range records {
		if ctx.Err() != nil {
			return nil
		}
		path := rec.Meta.RawExePath
		if path != "" && seen[localPathKey(path)] {
			out = append(out, rec)
			continue
		}
		fresh, ok := live[path]
		if !ok || !sameManualApplication(rec, fresh) {
			// Leave the original file and saved record untouched. This path
			// must not contribute to matching, sharing, upgrades or uninstall.
			rec.Entry.LocationUnavailable = true
			rec.Entry.ActuallyUsed = false
			out = append(out, rec)
			continue
		}
		fresh.AppID, fresh.DisplayName, fresh.DiscoverySource = rec.Entry.AppID, rec.Entry.DisplayName, "manual_enrolled"
		fresh.ActuallyUsed = true
		// Recorded links may contain private keys. Preserve them only for
		// the exact file explicitly linked on this machine.
		if rec.Entry.Source.ResolvedBy == "watcher_event" && rec.EntryDigest != "" && fileMatchesRecord(rec) && !hasSource(fresh.Source) {
			fresh.Source = rec.Entry.Source
			fresh.SourceStatus, fresh.PedigreeTier = model.SourceNeedsAI, model.Tier2Clues
		}
		rec.Entry = fresh
		// Do not trust cleanup commands or installation roots from a prior
		// registration. Manually enrolled entries have no uninstall authority.
		dir := filepath.Dir(path)
		if runtime.GOOS == "darwin" {
			dir = path
		}
		rec.Meta = scanner.LocalAppMeta{AppID: fresh.AppID, DisplayName: fresh.DisplayName, Publisher: fresh.Publisher, Manual: true,
			InstallKind: fresh.InstallKind, RawExePath: path, RawInstallDir: dir, ExeVersion: fresh.Version, MSIXFamily: fresh.Source.MSIXFamily}
		out = append(out, rec)
	}
	return out
}

func fileMatchesRecord(rec watcher.ManualEnrollRecord) bool {
	st, err := os.Stat(rec.Meta.RawExePath)
	return err == nil && rec.EntryDigest != "" && entryDigest(rec.Meta.RawExePath, st) == rec.EntryDigest
}

func sameManualApplication(rec watcher.ManualEnrollRecord, fresh model.AppEntry) bool {
	old := rec.Entry
	if rec.EntryDigest != "" && fileMatchesRecord(rec) {
		return true
	}
	id := savedIdentity(old)
	// Older enrollments sometimes used the filename as the product when
	// version resources were missing. It cannot establish identity on its own.
	if id.Product == scanner.CanonicalAppKey(strings.TrimSuffix(old.ExeName, filepath.Ext(old.ExeName))) && fresh.PEProductName == "" {
		id.Product = ""
	}
	if !id.matches(fresh) {
		return false
	}
	for _, signal := range old.ClueSignals {
		if !strings.HasPrefix(signal, "bundle_id:") {
			continue
		}
		for _, current := range fresh.ClueSignals {
			if current == signal {
				return true
			}
		}
		return false
	}
	// A replacement with no product/owner evidence needs a new enrollment.
	if rec.EntryDigest != "" {
		return id.Product != "" && (id.Publisher != "" || id.Signer != "")
	}
	return true
}
