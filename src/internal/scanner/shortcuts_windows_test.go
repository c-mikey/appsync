//go:build windows

package scanner

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// WScript.Shell may write a lossy ANSI target on non-Chinese Windows.
// Write through IShellLinkW and IPersistFile so both readers see a Unicode link.
func writeWideShortcut(t *testing.T, name, target, args, icon string, index int32) {
	t.Helper()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err != nil && err != syscall.Errno(1) {
		t.Fatal(err)
	}
	defer windows.CoUninitialize()
	check := func(hr uintptr) {
		t.Helper()
		if int32(hr) < 0 {
			t.Fatalf("writing %s: HRESULT 0x%08x", name, uint32(hr))
		}
	}
	var link *nativeShellLink
	hr, _, _ := shellLinkCreateInstance.Call(uintptr(unsafe.Pointer(&shellLinkClass)), 0, 1, uintptr(unsafe.Pointer(&shellLinkWideIID)), uintptr(unsafe.Pointer(&link)))
	check(hr)
	defer syscall.SyscallN(link.vtable.release, uintptr(unsafe.Pointer(link)))
	set := func(method uintptr, text string) {
		t.Helper()
		wide, err := windows.UTF16PtrFromString(text)
		if err != nil {
			t.Fatal(err)
		}
		hr, _, _ := syscall.SyscallN(method, uintptr(unsafe.Pointer(link)), uintptr(unsafe.Pointer(wide)))
		check(hr)
	}
	set(link.vtable.setPath, target)
	if args != "" {
		set(link.vtable.setArguments, args)
	}
	if icon != "" {
		wide, err := windows.UTF16PtrFromString(icon)
		if err != nil {
			t.Fatal(err)
		}
		hr, _, _ := syscall.SyscallN(link.vtable.setIconLocation, uintptr(unsafe.Pointer(link)), uintptr(unsafe.Pointer(wide)), uintptr(index))
		check(hr)
	}
	iid := windows.GUID{Data1: 0x0000010b, Data4: [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
	var file *struct {
		vtable *struct{ queryInterface, addRef, release, getClassID, isDirty, load, save uintptr }
	}
	hr, _, _ = syscall.SyscallN(link.vtable.queryInterface, uintptr(unsafe.Pointer(link)), uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&file)))
	check(hr)
	defer syscall.SyscallN(file.vtable.release, uintptr(unsafe.Pointer(file)))
	path, err := windows.UTF16PtrFromString(name)
	if err != nil {
		t.Fatal(err)
	}
	hr, _, _ = syscall.SyscallN(file.vtable.save, uintptr(unsafe.Pointer(file)), uintptr(unsafe.Pointer(path)), 1)
	check(hr)
}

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
	writeWideShortcut(t, plain, app, "", icon, -4)
	writeWideShortcut(t, withArgs, app, "--isolated", icon, 0)
	writeWideShortcut(t, idleLink, python, `"`+idle+`"`, "", 0)
	writeWideShortcut(t, missing, filepath.Join(root, "Missing.exe"), "", "", 0)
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
