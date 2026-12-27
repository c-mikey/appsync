//go:build windows

package uninstaller

import (
	"fmt"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

func cleanupEntryIdentity(path string, info os.FileInfo) (string, error) {
	if !info.IsDir() && !info.Mode().IsRegular() {
		return "", errChangedTarget
	}
	wide, err := windows.UTF16PtrFromString(`\\?\` + filepath.Clean(path))
	if err != nil {
		return "", err
	}
	handle, err := windows.CreateFile(wide, windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return "", err
	}
	defer windows.CloseHandle(handle)
	var file windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(handle, &file); err != nil {
		return "", err
	}
	if file.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return "", errChangedTarget
	}
	var basic struct {
		creationTime, accessTime, writeTime, changeTime int64
		attributes                                      uint32
		_                                               uint32
	}
	if err := windows.GetFileInformationByHandleEx(handle, windows.FileBasicInfo, (*byte)(unsafe.Pointer(&basic)), uint32(unsafe.Sizeof(basic))); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x:%x:%x:%x", file.VolumeSerialNumber, file.FileIndexHigh, file.FileIndexLow, basic.changeTime), nil
}
