//go:build windows

package service

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/scanner"
	"github.com/appsync-project/appsync/internal/watcher"
)

func TestManualEntriesDoNotBringBackWindowsTools(t *testing.T) {
	root := t.TempDir()
	system := filepath.Join(root, "Windows")
	t.Setenv("SystemRoot", system)
	record := func(dir string) watcher.ManualEnrollRecord {
		t.Helper()
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		exe := filepath.Join(dir, "calc.exe")
		if err := os.WriteFile(exe, nil, 0600); err != nil {
			t.Fatal(err)
		}
		return watcher.BuildManualRecord(&watcher.InspectExeResult{RawExePath: exe, SuggestedName: "Calculator"}, "")
	}
	builtin := record(filepath.Join(system, "System32"))
	other := record(filepath.Join(root, "Windows Tools"))
	packaged := record(filepath.Join(root, "Apps"))
	packaged.Entry.Source.MSIXFamily = "Microsoft.WindowsCalculator_8wekyb3d8bbwe"
	if result, err := watcher.InspectExeForEnroll(context.Background(), builtin.Meta.RawExePath); result != nil || err == nil || !strings.Contains(err.Error(), "Windows 自带工具") {
		t.Fatalf("manual enrollment did not explain exclusion: %+v, %v", result, err)
	}
	scan := model.ScanResult{Manifest: model.MachineManifest{OS: "windows"}}
	meta := make(map[string]scanner.LocalAppMeta)
	mergeManualRecords(&scan, meta, []watcher.ManualEnrollRecord{builtin, packaged, other}, nil)
	if len(scan.Manifest.Apps) != 1 || scan.Summary.TotalFound != 1 || len(meta) != 1 ||
		meta[other.Entry.AppID].RawExePath != other.Meta.RawExePath || len(scan.SharedAppIDs) != 1 || scan.SharedAppIDs[0] != other.Entry.AppID {
		t.Fatalf("manual inventory, metadata or share list diverged: %+v, %+v", scan, meta)
	}
}
