//go:build darwin

package scanner

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/appsync-project/appsync/internal/model"
)

func TestMacInventorySkipsSystemLocations(t *testing.T) {
	for path, want := range map[string]bool{
		"/System/Applications/Calculator.app":                                 true,
		"/System/Library/CoreServices/Finder.app":                             true,
		"/System/Cryptexes/App/System/Applications/Safari.app":                true,
		"/System/Volumes/Preboot/Cryptexes/App/System/Applications/Paint.app": true,
		"/System/Applications/../Other/Editor.app":                            false,
		"/System/Volumes/Data/Applications/Editor.app":                        false,
		"/Applications/Calculator.app":                                        false,
		"/Volumes/Storage/System/Applications/Editor.app":                     false,
	} {
		if got := isMacSystemBundlePath(path); got != want {
			t.Errorf("classification of %q = %t, want %t", path, got, want)
		}
	}
}

func TestMacInventorySeparatesPhysicalCopiesAndChecksBundleEntry(t *testing.T) {
	root := t.TempDir()
	first := writeMacFixture(t, filepath.Join(root, "One"), "Editor", "org.example.editor", "Editor", "1.1", "")
	second := writeMacFixture(t, filepath.Join(root, "Two"), "Editor", "org.example.editor", "Editor", "2.5", "")
	writeMacFixture(t, filepath.Join(root, "One"), "Outside", "org.example.outside", "../../editor", "1.0", "")
	linked := writeMacFixture(t, filepath.Join(root, "One"), "Linked", "org.example.linked", "Linked", "1.0", "")
	linkedExe := filepath.Join(linked, "Contents", "MacOS", "Linked")
	if err := os.Remove(linkedExe); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(first, "Contents", "MacOS", "Editor"), linkedExe); err != nil {
		t.Fatal(err)
	}
	aliasRoot := filepath.Join(root, "Alias to One")
	if err := os.Symlink(filepath.Dir(first), aliasRoot); err != nil {
		t.Fatal(err)
	}
	entries, meta := scanMacBundles(t.Context(), []string{filepath.Dir(first), aliasRoot, filepath.Dir(second)}, nil, model.NowRFC3339())
	if len(entries) != 2 || len(meta) != 2 || entries[0].AppID == entries[1].AppID || entries[0].Version != "1.1" || entries[1].Version != "2.5" {
		t.Fatalf("physical copies, aliases or non-local bundle entries were misidentified: %+v", entries)
	}
	if entries[0].Publisher != "" || entries[1].Publisher != "" {
		t.Fatal("the reverse-DNS bundle identifier was reported as a verified publisher")
	}
}

func TestMacReceiptsAndCaskLinksOnlyDescribeObservedEvidence(t *testing.T) {
	root := t.TempDir()
	bundle := writeMacFixture(t, root, "Editor", "org.example.editor", "Editor", "1.1", "")
	resolved, err := filepath.EvalSymlinks(bundle)
	if err != nil {
		t.Fatal(err)
	}
	receipt := filepath.Join(bundle, "Contents", "_MASReceipt", "receipt")
	writeMacFixtureFile(t, receipt, "")
	app, _ := inspectMacAppBundle(t.Context(), bundle, resolved, "example-editor", model.NowRFC3339())
	if app.Source.Kind != "homebrew_cask" || app.Source.WingetID != "brew:example-editor" || app.Source.MSIXFamily != "" ||
		!slices.Equal(app.ExactSignals, []string{"manager_registration:homebrew_cask"}) {
		t.Fatalf("a management record or empty receipt was interpreted as installation history: %+v", app)
	}
	writeMacFixtureFile(t, receipt, "observed receipt file")
	app, _ = inspectMacAppBundle(t.Context(), bundle, resolved, "", model.NowRFC3339())
	if app.Source.Kind != "app_store" || app.Source.MSIXFamily != "org.example.editor" ||
		!slices.Equal(app.ExactSignals, []string{"package_receipt:app_store"}) {
		t.Fatalf("receipt evidence was missing or overstated: %+v", app)
	}
	if err := os.Remove(receipt); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(bundle, "Contents", "Info.plist"), receipt); err != nil {
		t.Fatal(err)
	}
	if app, _ := inspectMacAppBundle(t.Context(), bundle, resolved, "", model.NowRFC3339()); app.Source.Kind == "app_store" {
		t.Fatal("arbitrary linked metadata was treated as an App Store receipt")
	}
}

func TestMacHomebrewRequiresAnInstalledArtifactAndUnambiguousCask(t *testing.T) {
	root := t.TempDir()
	app := writeMacFixture(t, filepath.Join(root, "Applications"), "Editor", "org.example.editor", "Editor", "1.1", "")
	appPath, err := filepath.EvalSymlinks(app)
	if err != nil {
		t.Fatal(err)
	}
	caskroom := filepath.Join(root, "Caskroom")
	writeMacFixture(t, filepath.Join(caskroom, "staged", "1.0"), "Uninstalled", "org.example.staged", "Uninstalled", "1.0", "")
	link := func(cask, version string) {
		t.Helper()
		path := filepath.Join(caskroom, cask, version, "Editor.app")
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(app, path); err != nil {
			t.Fatal(err)
		}
	}
	link("example-editor", "1.0")
	link("example-editor", "1.1")
	if got := scanHomebrewCasks(caskroom); len(got) != 1 || got[appPath] != "example-editor" {
		t.Fatalf("staged or duplicate artifacts confused cask evidence: %+v", got)
	}
	link("other-cask", "1.1")
	if got := scanHomebrewCasks(caskroom); len(got) != 0 {
		t.Fatalf("the same target was assigned to conflicting casks: %+v", got)
	}
}

func TestMacIconsRequireAnApplicationResourceWithinBundle(t *testing.T) {
	root := t.TempDir()
	bundle := writeMacFixture(t, root, "Editor", "org.example.editor", "Editor", "1.1", "")
	writeMacFixtureFile(t, filepath.Join(bundle, "Contents", "Resources", "DocumentType.icns"), "sample")
	if got := findMacAppIconFile(bundle); got != "" {
		t.Fatalf("a document icon was returned as the application icon: %q", got)
	}
	bundle = writeMacFixture(t, root, "Other", "org.example.other", "Other", "1.1", "AppIcon")
	icon := filepath.Join(bundle, "Contents", "Resources", "AppIcon.icns")
	outside := filepath.Join(root, "OtherProduct.icns")
	writeMacFixtureFile(t, outside, "sample")
	if err := os.MkdirAll(filepath.Dir(icon), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, icon); err != nil {
		t.Fatal(err)
	}
	if got := findMacAppIconFile(bundle); got != "" {
		t.Fatalf("a symlink to an unrelated icon was accepted: %q", got)
	}
	if err := os.Remove(icon); err != nil {
		t.Fatal(err)
	}
	writeMacFixtureFile(t, icon, "sample")
	if got := findMacAppIconFile(bundle); got != icon {
		t.Fatalf("a bundle's declared application icon was not used: %q", got)
	}
}

func writeMacFixture(t *testing.T, dir, name, bundleID, exe, version, icon string) string {
	t.Helper()
	bundle := filepath.Join(dir, name+".app")
	writeMacFixtureFile(t, filepath.Join(bundle, "Contents", "Info.plist"),
		`<?xml version="1.0"?><plist version="1.0"><dict>`+
			`<key>CFBundleName</key><string>`+name+`</string>`+
			`<key>CFBundleIdentifier</key><string>`+bundleID+`</string>`+
			`<key>CFBundleExecutable</key><string>`+exe+`</string>`+
			`<key>CFBundleShortVersionString</key><string>`+version+`</string>`+
			`<key>CFBundleIconFile</key><string>`+icon+`</string></dict></plist>`)
	if filepath.Base(exe) == exe {
		writeMacFixtureFile(t, filepath.Join(bundle, "Contents", "MacOS", exe), "test executable")
	}
	return bundle
}

func writeMacFixtureFile(t *testing.T, file, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
}
