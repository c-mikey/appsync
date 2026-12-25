//go:build windows

package scanner

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func TestIconResourceIsDataOnly(t *testing.T) {
	t.Setenv("ICON_HOME", `C:\Example, Inc`)
	path, index := iconResource(`"%ICON_HOME%\App.DLL", -123`)
	if path != `C:\Example, Inc\App.DLL` || index != -123 {
		t.Fatalf("unexpected resource %q, %d", path, index)
	}
	for _, invalid := range []string{`app.ico`, `\\server\share\foo.dll`, `C:\app.exe /remove`, `C:\app.exe:extra.ico`, `C:\image.txt`} {
		if p, _ := iconResource(invalid); p != "" {
			t.Errorf("unexpected icon reference %s", p)
		}
	}
}

func TestPackageIconUsesUnplatedResourceAndInvalidatesOnUpdate(t *testing.T) {
	dir := t.TempDir()
	logo := filepath.Join(dir, "App.png")
	preferred := filepath.Join(dir, "App.targetsize-96_altform-unplated.png")
	write := func(path string, c color.RGBA) string {
		img := image.NewRGBA(image.Rect(0, 0, 16, 16))
		for i := range img.Pix {
			img.Pix[i] = []byte{c.R, c.G, c.B, c.A}[i%4]
		}
		var b bytes.Buffer
		if err := png.Encode(&b, img); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, b.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
		raw, err := normalizeAppIconPNG(b.Bytes())
		if err != nil {
			t.Fatal(err)
		}
		return "data:image/png;base64," + base64.StdEncoding.EncodeToString(raw)
	}
	first := write(preferred, color.RGBA{G: 255, A: 255})
	second := write(logo, color.RGBA{R: 255, A: 255})
	const family = "Example.Editor_abcdefghijklm"
	read := func(version string) string {
		return ExtractAppIconsBatch(context.Background(), dir, map[string]LocalAppMeta{
			"app": {MSIXFamily: family, StartID: family + "!App", DisplayIcon: logo, PackageVersion: version},
		})["app"]
	}
	if read("1") != first {
		t.Fatal("unplated icon was not preferred")
	}
	write(preferred, color.RGBA{})
	if read("1") != first || read("2") != second {
		t.Fatal("cache must be versioned and transparent icons must be skipped")
	}
}

func TestSharedIconIsNormalizedOnce(t *testing.T) {
	exe := filepath.Join(os.Getenv("SystemRoot"), "notepad.exe")
	if _, err := os.Stat(exe); err != nil {
		t.Skip("notepad unavailable")
	}
	dir := t.TempDir()
	apps := map[string]LocalAppMeta{
		"first":   {DisplayIcon: exe + ",0"},
		"second":  {DisplayIcon: exe + ",0"},
		"missing": {},
	}
	cold := ExtractAppIconsBatch(context.Background(), dir, apps)
	warm := ExtractAppIconsBatch(context.Background(), dir, apps)
	if len(cold) != 2 || cold["first"] == "" || cold["first"] != cold["second"] ||
		cold["first"] != warm["first"] || cold["second"] != warm["second"] {
		t.Fatal("shared resource must return identical PNGs, and missing evidence must stay missing")
	}
}
