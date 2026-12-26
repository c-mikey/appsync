package uninstaller

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSelectionMustStillBelongToProduct(t *testing.T) {
	item := LeftoverItem{Path: "example", Kind: LeftoverFile}
	if ValidateSelection([]LeftoverItem{item}, []LeftoverItem{item}) != nil {
		t.Fatal("unchanged selection rejected")
	}
	for _, current := range [][]LeftoverItem{nil, {{Path: "example", Kind: LeftoverDir}}, {{Path: "another", Kind: LeftoverFile}}} {
		if ValidateSelection([]LeftoverItem{item}, current) == nil {
			t.Fatal("stale item accepted")
		}
	}
}

func TestResolveSelectionUsesCurrentScanDetails(t *testing.T) {
	selected := LeftoverItem{Path: "example", Kind: LeftoverFile, SizeBytes: 999}
	current := LeftoverItem{Path: "example", Kind: LeftoverFile, SizeBytes: 5}
	items, err := ResolveSelection([]LeftoverItem{selected}, []LeftoverItem{current})
	if err != nil || len(items) != 1 || items[0].SizeBytes != current.SizeBytes {
		t.Fatalf("selection reused stale metadata: %+v, %v", items, err)
	}
}

func TestCleanupPreviewRejectsStaleIDsAndChangedTargets(t *testing.T) {
	preview := LeftoverItem{ID: "preview-item", Path: "example", Kind: LeftoverFile, snapshot: targetSnapshot{metadata: "original"}}
	changed := preview
	changed.snapshot.metadata = "replacement"
	for _, tt := range []struct {
		name     string
		selected []LeftoverItem
		current  []LeftoverItem
	}{
		{"old preview", []LeftoverItem{{ID: "old-item", Path: preview.Path, Kind: preview.Kind}}, []LeftoverItem{preview}},
		{"changed target", []LeftoverItem{preview}, []LeftoverItem{changed}},
		{"duplicate", []LeftoverItem{preview, preview}, []LeftoverItem{preview}},
		{"empty selection", nil, []LeftoverItem{preview}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := ResolvePreview(tt.selected, []LeftoverItem{preview}, tt.current); err == nil {
				t.Fatal("invalid preview accepted")
			}
		})
	}
	if _, err := ResolvePreview([]LeftoverItem{preview}, []LeftoverItem{preview}, []LeftoverItem{preview}); err != nil {
		t.Fatal(err)
	}
}

func TestFileSnapshotRejectsAReplacementWithTheSameMetadata(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "entry.exe")
	write := func() {
		t.Helper()
		if err := os.WriteFile(path, []byte("example"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	stat := func() os.FileInfo {
		t.Helper()
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		return info
	}
	write()
	original := stat()
	preview, ok := fileTargetSnapshot(path, original)
	if !ok {
		t.Fatal("could not snapshot the original file")
	}
	if err := os.Rename(path, filepath.Join(dir, "original.exe")); err != nil {
		t.Fatal(err)
	}
	write()
	if err := os.Chtimes(path, original.ModTime(), original.ModTime()); err != nil {
		t.Fatal(err)
	}
	current, ok := fileTargetSnapshot(path, stat())
	if !ok || preview.matches(current) {
		t.Fatal("replacement was indistinguishable from the original file")
	}
}
