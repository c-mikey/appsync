package watcher

import (
	"os"
	"path/filepath"
	"testing"
)

func TestManualRecordsAreKeyedByPath(t *testing.T) {
	root := t.TempDir()
	for _, dir := range []string{"a", "b", "a"} {
		r := BuildManualRecord(&InspectExeResult{RawExePath: filepath.Join(root, dir, "test.exe"), SuggestedName: "Test"}, "Test")
		if err := SaveManualRecord(root, r); err != nil {
			t.Fatal(err)
		}
	}
	records, err := ReadManualRecords(root)
	if err != nil || len(records) != 2 || records[0].Entry.AppID == records[1].Entry.AppID || records[1].Entry.AppID != records[1].Meta.AppID {
		t.Fatal(records, err)
	}
	path := filepath.Join(root, "manual-apps.json")
	if err := os.WriteFile(path, []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	if SaveManualRecord(root, records[0]) == nil {
		t.Fatal("damaged file overwritten")
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != "broken" {
		t.Fatal("lost existing records")
	}
}
