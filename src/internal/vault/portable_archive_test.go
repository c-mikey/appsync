package vault

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestPortableAppArchiveRequiresApprovedPrimary(t *testing.T) {
	dir := t.TempDir()
	entry := filepath.Join(dir, "App.exe")
	private := filepath.Join(dir, "Profile 1", "Private.exe")
	if err := os.MkdirAll(filepath.Dir(private), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{entry, private} {
		if err := os.WriteFile(path, []byte("fixture entry"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if !PortableArchiveEntryAllowed(dir, entry) || PortableArchiveEntryAllowed(dir, private) {
		t.Fatal("archive and share eligibility disagreed with the program scope")
	}
	if _, err := PlanPortableAppArchive(dir, private); err == nil {
		t.Fatal("planned an archive whose requested entry was outside the program scope")
	}
	if _, err := PlanPortableAppArchive(dir, filepath.Join(dir, "Missing.exe")); err == nil {
		t.Fatal("planned an archive lacking the exact requested entry")
	}
	want := fmt.Sprintf("%x", sha256.Sum256([]byte("fixture entry")))
	if got, err := PortableArchiveEntrySHA256(t.Context(), dir, entry); err != nil || got != want {
		t.Fatalf("entry digest = %q, %v", got, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if got, err := PortableArchiveEntrySHA256(ctx, dir, entry); got != "" || !errors.Is(err, context.Canceled) {
		t.Fatalf("a canceled entry read produced a digest: %q, %v", got, err)
	}
}

func TestPortableAppArchiveRejectsReplacementAfterPlanning(t *testing.T) {
	for _, target := range []string{"file", "folder"} {
		t.Run(target, func(t *testing.T) {
			parent := t.TempDir()
			dir := filepath.Join(parent, "App")
			entry := filepath.Join(dir, "App.exe")
			if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(entry, []byte("original bytes"), 0o600); err != nil {
				t.Fatal(err)
			}
			original, err := os.Stat(entry)
			if err != nil {
				t.Fatal(err)
			}
			plan, err := PlanPortableAppArchive(dir, entry)
			if err != nil {
				t.Fatal(err)
			}
			previous := entry
			if target == "folder" {
				previous = dir
			}
			if err := os.Rename(previous, filepath.Join(parent, "previous")); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(entry, []byte("replacement xy"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chtimes(entry, original.ModTime(), original.ModTime()); err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			if err := plan.WriteZIP(&out); err == nil {
				t.Fatalf("an archive accepted a replacement %s", target)
			}
			if out.Len() != 0 {
				archive, err := zip.NewReader(bytes.NewReader(out.Bytes()), int64(out.Len()))
				if err != nil || len(archive.File) != 0 {
					t.Fatal("replacement produced archive entries")
				}
			}
		})
	}
}
