//go:build windows

package scanner

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	shellLinkCreateInstance = windows.NewLazySystemDLL("ole32.dll").NewProc("CoCreateInstance")
	shellLinkMemoryStream   = windows.NewLazySystemDLL("shlwapi.dll").NewProc("SHCreateMemStream")
	shellLinkReleaseStream  = windows.NewLazySystemDLL("shlwapi.dll").NewProc("IUnknown_AtomicRelease")
	shellLinkClass          = windows.GUID{Data1: 0x00021401, Data4: [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
	shellLinkWideIID        = windows.GUID{Data1: 0x000214f9, Data4: [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
	shellLinkStreamIID      = windows.GUID{Data1: 0x00000109, Data4: [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
)

type nativeShellLink struct {
	vtable *struct {
		queryInterface, addRef, release, getPath, getIDList, setIDList,
		getDescription, setDescription, getWorkingDirectory, setWorkingDirectory,
		getArguments, setArguments, getHotkey, setHotkey, getShowCmd, setShowCmd,
		getIconLocation, setIconLocation, setRelativePath, resolve, setPath uintptr
	}
}

type shortcutPersistStream struct {
	vtable *struct {
		queryInterface, addRef, release, getClassID, isDirty, load uintptr
	}
}

type shortcutProperties struct {
	TargetPath, Arguments, IconLocation string
}

func desktopShortcutDirectories() []string {
	var dirs []string
	for _, entry := range []struct{ env, suffix string }{
		{"APPDATA", `Microsoft\Windows\Start Menu\Programs`},
		{"ProgramData", `Microsoft\Windows\Start Menu\Programs`},
		{"USERPROFILE", `Desktop`},
		{"PUBLIC", `Desktop`},
		{"APPDATA", `Microsoft\Internet Explorer\Quick Launch\User Pinned\TaskBar`},
	} {
		if base := os.Getenv(entry.env); base != "" {
			dirs = append(dirs, filepath.Join(base, entry.suffix))
		}
	}
	return dirs
}

// The verified drive roots constrain file access, including through links in
// parent directories. In particular an absolute UNC reparse target is refused.
type shortcutVolumes map[string]*os.Root

func (v shortcutVolumes) close() {
	for _, root := range v {
		if root != nil {
			_ = root.Close()
		}
	}
}

func (v shortcutVolumes) path(path string) (*os.Root, string) {
	if !filepath.IsAbs(path) || len(filepath.VolumeName(path)) != 2 || strings.ContainsAny(path[2:], `:"<>|?*`) {
		return nil, ""
	}
	path = filepath.Clean(path)
	volume := strings.ToUpper(filepath.VolumeName(path)) + `\`
	root, exists := v[volume]
	if !exists {
		wide, err := windows.UTF16PtrFromString(volume)
		if err == nil {
			switch windows.GetDriveType(wide) {
			case windows.DRIVE_FIXED, windows.DRIVE_REMOVABLE, windows.DRIVE_CDROM, windows.DRIVE_RAMDISK:
				root, _ = os.OpenRoot(volume)
			}
		}
		v[volume] = root
	}
	rel := path[len(volume):]
	if rel == "" {
		rel = "."
	}
	return root, rel
}

func shortcutAttributes(info fs.FileInfo) uint32 {
	if attr, ok := info.Sys().(*syscall.Win32FileAttributeData); ok {
		return attr.FileAttributes
	}
	return 0
}

func offlineShortcutFile(info fs.FileInfo) bool {
	const recallOnOpen = 0x40000
	const recallOnDataAccess = 0x400000
	const external = windows.FILE_ATTRIBUTE_REPARSE_POINT | windows.FILE_ATTRIBUTE_OFFLINE | recallOnOpen | recallOnDataAccess
	return info.Mode().IsRegular() && shortcutAttributes(info)&external == 0
}

func (v shortcutVolumes) regular(path string) bool {
	root, relative := v.path(path)
	if root == nil {
		return false
	}
	info, err := root.Lstat(relative)
	return err == nil && offlineShortcutFile(info)
}

func (v shortcutVolumes) files(ctx context.Context, dirs []string) []string {
	var paths []string
	for _, dir := range dirs {
		root, relative := v.path(dir)
		if root == nil || ctx.Err() != nil {
			continue
		}
		base := filepath.ToSlash(relative)
		_ = fs.WalkDir(root.FS(), base, func(name string, entry fs.DirEntry, walkErr error) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			if walkErr != nil || name == base {
				return nil
			}
			info, err := entry.Info()
			if err != nil {
				return nil
			}
			const skipAttributes = windows.FILE_ATTRIBUTE_HIDDEN | windows.FILE_ATTRIBUTE_SYSTEM | windows.FILE_ATTRIBUTE_REPARSE_POINT | windows.FILE_ATTRIBUTE_OFFLINE
			if shortcutAttributes(info)&skipAttributes != 0 {
				if entry.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			if offlineShortcutFile(info) && strings.EqualFold(filepath.Ext(name), ".lnk") {
				paths = append(paths, filepath.Join(root.Name(), filepath.FromSlash(name)))
			}
			return nil
		})
	}
	return paths
}

func (v shortcutVolumes) item(path string, props shortcutProperties) (shortcutItem, bool) {
	target := expandWindowsEnv(props.TargetPath)
	if !strings.EqualFold(filepath.Ext(target), ".exe") || !v.regular(target) {
		return shortcutItem{}, false
	}
	target = filepath.Clean(target)
	item := shortcutItem{ShortcutName: strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)), TargetPath: target}
	if props.Arguments == "" {
		icon, index := iconResource(props.IconLocation)
		if v.regular(icon) {
			item.IconLocation = icon + "," + strconv.FormatInt(int64(index), 10)
		}
	}
	if strings.EqualFold(filepath.Base(target), "pythonw.exe") {
		idle := filepath.Join(filepath.Dir(target), `Lib\idlelib\idle.pyw`)
		arg := strings.TrimSpace(props.Arguments)
		if len(arg) >= 2 && arg[0] == '"' && arg[len(arg)-1] == '"' {
			arg = arg[1 : len(arg)-1]
		}
		item.PythonIdle = strings.EqualFold(filepath.Base(arg), "idle.pyw") && v.regular(idle) &&
			v.regular(arg) && MatchesResolvedEntry(arg, idle)
	}
	return item, true
}

func discoverShortcuts(ctx context.Context) []shortcutItem {
	volumes := make(shortcutVolumes)
	defer volumes.close()
	paths := volumes.files(ctx, desktopShortcutDirectories())
	items, err := scanNativeShortcuts(ctx, volumes, paths)
	if err != nil && ctx.Err() == nil {
		return scanShortcutFallback(ctx, volumes, paths)
	}
	return items
}

func scanNativeShortcuts(ctx context.Context, volumes shortcutVolumes, paths []string) ([]shortcutItem, error) {
	if len(paths) == 0 {
		return nil, nil
	}
	if err := shellLinkMemoryStream.Find(); err != nil {
		return nil, err
	}
	if err := shellLinkCreateInstance.Find(); err != nil {
		return nil, err
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err != nil && err != syscall.Errno(1) {
		return nil, err
	}
	defer windows.CoUninitialize()
	items := make([]shortcutItem, 0, len(paths))
	for _, path := range paths {
		if ctx.Err() != nil {
			break
		}
		data, err := volumes.readShortcut(path)
		if err != nil || len(data) == 0 {
			continue
		}
		props, err := readNativeShortcut(data)
		if err != nil {
			return nil, err
		}
		if item, ok := volumes.item(path, props); ok {
			items = append(items, item)
		}
	}
	return items, nil
}

func (v shortcutVolumes) readShortcut(path string) ([]byte, error) {
	const maxSize = 1 << 20
	root, relative := v.path(path)
	if root == nil {
		return nil, errors.New("shortcut is not on a local drive")
	}
	info, err := root.Lstat(relative)
	if err != nil || !offlineShortcutFile(info) || info.Size() > maxSize {
		return nil, errors.New("shortcut is unavailable locally")
	}
	file, err := root.Open(relative)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !os.SameFile(info, opened) || !offlineShortcutFile(opened) {
		return nil, errors.New("shortcut changed before reading")
	}
	data, err := io.ReadAll(io.LimitReader(file, maxSize+1))
	if len(data) > maxSize {
		return nil, errors.New("shortcut exceeds the local limit")
	}
	return data, err
}

// IPersistStream reads only the supplied bytes. GetPath requests the stored
// value; no shell link resolution or target opening is performed by this code.
func readNativeShortcut(data []byte) (shortcutProperties, error) {
	const inProcessServer = 1
	var link *nativeShellLink
	result, _, _ := shellLinkCreateInstance.Call(uintptr(unsafe.Pointer(&shellLinkClass)), 0, inProcessServer,
		uintptr(unsafe.Pointer(&shellLinkWideIID)), uintptr(unsafe.Pointer(&link)))
	if int32(result) < 0 || link == nil {
		return shortcutProperties{}, fmt.Errorf("create Shell Link: Windows 0x%08X", uint32(result))
	}
	defer syscall.SyscallN(link.vtable.release, uintptr(unsafe.Pointer(link)))
	var persist *shortcutPersistStream
	result, _, _ = syscall.SyscallN(link.vtable.queryInterface, uintptr(unsafe.Pointer(link)),
		uintptr(unsafe.Pointer(&shellLinkStreamIID)), uintptr(unsafe.Pointer(&persist)))
	if int32(result) < 0 || persist == nil {
		return shortcutProperties{}, fmt.Errorf("load Shell Link stream: Windows 0x%08X", uint32(result))
	}
	defer syscall.SyscallN(persist.vtable.release, uintptr(unsafe.Pointer(persist)))
	stream, _, _ := shellLinkMemoryStream.Call(uintptr(unsafe.Pointer(unsafe.SliceData(data))), uintptr(len(data)))
	if stream == 0 {
		return shortcutProperties{}, errors.New("create Shell Link memory stream")
	}
	defer func() {
		// SHCreateMemStream returns a native interface handle. Release the
		// reference through the shell API without dereferencing it in Go.
		shellLinkReleaseStream.Call(uintptr(unsafe.Pointer(&stream)))
		runtime.KeepAlive(data)
	}()
	result, _, _ = syscall.SyscallN(persist.vtable.load, uintptr(unsafe.Pointer(persist)), stream)
	if int32(result) < 0 {
		return shortcutProperties{}, nil
	}
	var buf [32768]uint16
	const rawPath = 4
	result, _, _ = syscall.SyscallN(link.vtable.getPath, uintptr(unsafe.Pointer(link)), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), 0, rawPath)
	if int32(result) != 0 {
		return shortcutProperties{}, nil
	}
	props := shortcutProperties{TargetPath: windows.UTF16ToString(buf[:])}
	buf[0] = 0
	result, _, _ = syscall.SyscallN(link.vtable.getArguments, uintptr(unsafe.Pointer(link)), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if int32(result) != 0 {
		return shortcutProperties{}, nil
	}
	props.Arguments = windows.UTF16ToString(buf[:])
	if props.Arguments == "" {
		buf[0] = 0
		var index int32
		result, _, _ = syscall.SyscallN(link.vtable.getIconLocation, uintptr(unsafe.Pointer(link)), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), uintptr(unsafe.Pointer(&index)))
		if int32(result) == 0 && buf[0] != 0 {
			props.IconLocation = windows.UTF16ToString(buf[:]) + "," + strconv.FormatInt(int64(index), 10)
		}
	}
	return props, nil
}
