//go:build windows

package scanner

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"image"
	"image/color"
	"image/draw"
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
	dir := t.TempDir()
	resource := filepath.Join(dir, "Shared.ico")
	writeTestICO(t, resource)
	apps := map[string]LocalAppMeta{
		"first":   {DisplayIcon: resource + ",0"},
		"second":  {DisplayIcon: resource + ",0"},
		"missing": {},
	}
	cold := ExtractAppIconsBatch(context.Background(), dir, apps)
	warm := ExtractAppIconsBatch(context.Background(), dir, apps)
	if len(cold) != 2 || cold["first"] == "" || cold["first"] != cold["second"] ||
		cold["first"] != warm["first"] || cold["second"] != warm["second"] {
		t.Fatal("shared resource must return identical PNGs, and missing evidence must stay missing")
	}
}

func TestWindowsIconRequiresAnExplicitResource(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	linkedIcon := filepath.Join(dir, "Launcher.ico")
	writeTestICO(t, linkedIcon)
	missingResource := filepath.Join(dir, "Removed.ico")
	apps := map[string]LocalAppMeta{
		"resource-free": {RawExePath: exe},
		"linked": {
			RawExePath:          exe,
			DisplayIcon:         missingResource,
			ShortcutIconSources: []string{linkedIcon + ",0"},
		},
		"ambiguous": {
			RawExePath:          exe,
			ShortcutIconSources: []string{linkedIcon + ",0", linkedIcon + ",1"},
		},
		"missing-entry": {
			RawExePath:          filepath.Join(dir, "missing.exe"),
			ShortcutIconSources: []string{linkedIcon + ",0"},
		},
	}
	icons := ExtractAppIconsBatch(context.Background(), dir, apps)
	if len(icons) != 1 || !IsUsableAppIcon(icons["linked"]) {
		t.Fatalf("expected a real icon solely for the exact shortcut resource, got %d icons", len(icons))
	}
	if err := os.Remove(linkedIcon); err != nil {
		t.Fatal(err)
	}
	if got := ExtractAppIconsBatch(context.Background(), dir, apps); len(got) != 0 {
		t.Fatalf("removed shortcut image must invalidate the cache, got %d icons", len(got))
	}
}

func writeTestICO(t *testing.T, path string) {
	t.Helper()
	img := image.NewUniform(color.RGBA{R: 0xe2, G: 0x62, B: 0x31, A: 0xff})
	bitmap := image.NewRGBA(image.Rect(0, 0, 32, 32))
	draw.Draw(bitmap, bitmap.Bounds(), img, image.Point{}, draw.Src)
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, bitmap); err != nil {
		t.Fatal(err)
	}
	header := []byte{0, 0, 1, 0, 1, 0, 32, 32, 0, 0, 1, 0, 32, 0, 0, 0, 0, 0, 22, 0, 0, 0}
	binary.LittleEndian.PutUint32(header[14:18], uint32(encoded.Len()))
	if err := os.WriteFile(path, append(header, encoded.Bytes()...), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestIsUsableAppIconValidatesPeerData(t *testing.T) {
	for _, data := range []string{
		"",
		"https://example.com/logo.png",
		iconDataPrefix + "invalid!",
		iconDataPrefix + base64.StdEncoding.EncodeToString([]byte("not a PNG")),
	} {
		if IsUsableAppIcon(data) {
			t.Errorf("invalid image accepted: %q", data)
		}
	}
	for _, img := range []image.Image{
		image.NewNRGBA(image.Rect(0, 0, 16, 16)),
		image.NewNRGBA(image.Rect(0, 0, maxIconSide+1, 1)),
	} {
		var encoded bytes.Buffer
		if err := png.Encode(&encoded, img); err != nil {
			t.Fatal(err)
		}
		if IsUsableAppIcon(iconDataPrefix + base64.StdEncoding.EncodeToString(encoded.Bytes())) {
			t.Errorf("unusable PNG accepted: %v", img.Bounds())
		}
	}
}
