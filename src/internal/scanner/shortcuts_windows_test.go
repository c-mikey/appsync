//go:build windows

package scanner

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestNativeShortcutsReadLocalTargetIconAndArguments(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	app := filepath.Join(root, "应用.exe")
	icon := filepath.Join(root, "图标,资源.ico")
	python := filepath.Join(root, "pythonw.exe")
	idle := filepath.Join(root, `Lib\idlelib\idle.pyw`)
	for _, path := range []string{app, icon, python, idle, filepath.Join(root, "damaged.lnk")} {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("local test fixture"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	plain := filepath.Join(root, "Launch.lnk")
	withArgs := filepath.Join(root, "Profile.lnk")
	idleLink := filepath.Join(root, "IDLE.lnk")
	missing := filepath.Join(root, "Missing.lnk")
	input, err := json.Marshal([]map[string]string{
		{"Path": plain, "Target": app, "Icon": icon + ",-4"},
		{"Path": withArgs, "Target": app, "Icon": icon + ",0", "Arguments": "--isolated"},
		{"Path": idleLink, "Target": python, "Arguments": `"` + idle + `"`},
		{"Path": missing, "Target": filepath.Join(root, "Missing.exe")},
	})
	if err != nil {
		t.Fatal(err)
	}
	const script = `
$reader = [IO.StreamReader]::new([Console]::OpenStandardInput(), [Text.Encoding]::UTF8)
$shell = New-Object -ComObject WScript.Shell
$links = $reader.ReadToEnd() | ConvertFrom-Json
foreach ($item in $links) {
  $link = $shell.CreateShortcut($item.Path)
  $link.TargetPath = $item.Target
  if ($item.Icon) { $link.IconLocation = $item.Icon }
  if ($item.Arguments) { $link.Arguments = $item.Arguments }
  $link.Save()
}
`
	cmd := hiddenPSCmd(t.Context(), script)
	cmd.Stdin = bytes.NewReader(input)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("write shortcut fixtures: %v (%s)", err, out)
	}
	volumes := make(shortcutVolumes)
	defer volumes.close()
	paths := volumes.files(t.Context(), []string{root})
	got, err := scanNativeShortcuts(t.Context(), volumes, paths)
	if err != nil {
		t.Fatal(err)
	}
	want := []shortcutItem{
		{ShortcutName: "IDLE", TargetPath: python, PythonIdle: true},
		{ShortcutName: "Launch", TargetPath: app, IconLocation: icon + ",-4"},
		{ShortcutName: "Profile", TargetPath: app},
	}
	if !slices.Equal(got, want) {
		for _, link := range paths {
			if data, err := volumes.readShortcut(link); err == nil {
				t.Logf("fixture %s (%d bytes)", filepath.Base(link), len(data))
			}
		}
		t.Logf("shell: %+v", scanShortcutFallback(t.Context(), volumes, paths))
		t.Fatalf("loaded shortcuts %+v, want %+v", got, want)
	}
	if fallback := scanShortcutFallback(t.Context(), volumes, paths); !slices.Equal(fallback, want) {
		t.Fatalf("fallback shortcuts %+v, want %+v", fallback, want)
	}
	if _, ok := volumes.item("network.lnk", shortcutProperties{TargetPath: `\\example.invalid\share\App.exe`}); ok {
		t.Fatal("UNC shortcut was accepted as a local item")
	}
	if _, ok := volumes.item("relative.lnk", shortcutProperties{TargetPath: `relative.exe`}); ok {
		t.Fatal("a relative shortcut accessed the scanner working directory")
	}
}

func TestNativeShortcutInventoryParity(t *testing.T) {
	if os.Getenv("APPSYNC_SHORTCUT_QA") != "1" {
		t.Skip("opt-in read-only inventory timing")
	}
	var got, legacy []shortcutItem
	var total time.Duration
	for range 3 {
		volumes := make(shortcutVolumes)
		start := time.Now()
		paths := volumes.files(t.Context(), desktopShortcutDirectories())
		var err error
		got, err = scanNativeShortcuts(t.Context(), volumes, paths)
		elapsed := time.Since(start)
		volumes.close()
		if err != nil {
			t.Fatal(err)
		}
		total += elapsed
		t.Logf("native: %d valid of %d enumerated in %s", len(got), len(paths), elapsed)
	}
	start := time.Now()
	legacy = scanShortcuts(t.Context())
	t.Logf("legacy: %d valid in %s; native mean %s", len(legacy), time.Since(start), total/3)
	missing, added := shortcutResultDifferences(legacy, got), shortcutResultDifferences(got, legacy)
	if missing != 0 || added != 0 {
		t.Fatalf("native and legacy results differ: %d legacy-only, %d native-only", missing, added)
	}
}

func shortcutResultDifferences(want, have []shortcutItem) int {
	counts := make(map[shortcutItem]int)
	normalize := func(item shortcutItem) shortcutItem {
		item.ShortcutName, item.TargetPath, item.IconLocation = strings.ToLower(item.ShortcutName), strings.ToLower(item.TargetPath), strings.ToLower(item.IconLocation)
		return item
	}
	for _, item := range have {
		counts[normalize(item)]++
	}
	missing := 0
	for _, item := range want {
		item = normalize(item)
		if counts[item] > 0 {
			counts[item]--
		} else {
			missing++
		}
	}
	return missing
}
