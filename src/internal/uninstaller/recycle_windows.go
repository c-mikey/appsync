//go:build windows

package uninstaller

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	coCreateFileOperation = windows.NewLazySystemDLL("ole32.dll").NewProc("CoCreateInstance")
	shCreateShellItem     = windows.NewLazySystemDLL("shell32.dll").NewProc("SHCreateItemFromParsingName")

	fileOperationCLSID = windows.GUID{Data1: 0x3ad05575, Data2: 0x8857, Data3: 0x4850, Data4: [8]byte{0x92, 0x77, 0x11, 0xb8, 0x5b, 0xdb, 0x8e, 0x09}}
	fileOperationIID   = windows.GUID{Data1: 0x947aab5f, Data2: 0x0a5c, Data3: 0x4c13, Data4: [8]byte{0xb4, 0xd6, 0x4b, 0xf7, 0x83, 0x6f, 0xc9, 0xf8}}
	shellItemIID       = windows.GUID{Data1: 0x43826d1e, Data2: 0xe718, Data3: 0x42ee, Data4: [8]byte{0xbc, 0x55, 0xa1, 0xe2, 0x61, 0xc3, 0x7b, 0xfe}}
)

type shellItem struct {
	vtable *struct{ queryInterface, addRef, release uintptr }
}

type fileOperation struct {
	vtable *struct {
		queryInterface, addRef, release uintptr
		advise, unadvise, setOperationFlags, setProgressMessage, setProgressDialog,
		setProperties, setOwnerWindow, applyPropertiesToItem, applyPropertiesToItems,
		renameItem, renameItems, moveItem, moveItems, copyItem, copyItems, deleteItem,
		deleteItems, newItem, performOperations, getAnyOperationsAborted uintptr
	}
}

func comOperationError(operation string, result uintptr) error {
	if int32(result) >= 0 {
		return nil
	}
	return fmt.Errorf("%s失败（Windows 0x%08X）", operation, uint32(result))
}

func moveToRecycleBin(ctx context.Context, path string, confirm ...func() error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !hasPlainExistingPath(path) {
		return errors.New("无法确认回收站目标仍位于原路径")
	}
	path = filepath.Clean(path)
	volume, err := windows.UTF16PtrFromString(filepath.VolumeName(path) + `\`)
	if err != nil || windows.GetDriveType(volume) != windows.DRIVE_FIXED {
		return errors.New("该位置无法确认支持 Windows 回收站")
	}
	widePath, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	const apartmentThreaded = 0x2
	// CoInitializeEx reports S_FALSE if this apartment was already initialized.
	if err := windows.CoInitializeEx(0, apartmentThreaded); err != nil && err != syscall.Errno(1) {
		return err
	}
	defer windows.CoUninitialize()

	const inProcessServer = 0x1
	var operation *fileOperation
	result, _, _ := coCreateFileOperation.Call(
		uintptr(unsafe.Pointer(&fileOperationCLSID)), 0, inProcessServer,
		uintptr(unsafe.Pointer(&fileOperationIID)), uintptr(unsafe.Pointer(&operation)),
	)
	if err := comOperationError("初始化回收站操作", result); err != nil {
		return err
	}
	defer syscall.SyscallN(operation.vtable.release, uintptr(unsafe.Pointer(operation)))

	var item *shellItem
	result, _, _ = shCreateShellItem.Call(
		uintptr(unsafe.Pointer(widePath)), 0,
		uintptr(unsafe.Pointer(&shellItemIID)), uintptr(unsafe.Pointer(&item)),
	)
	if err := comOperationError("定位回收站目标", result); err != nil {
		return err
	}
	defer syscall.SyscallN(item.vtable.release, uintptr(unsafe.Pointer(item)))

	const (
		silent              = 0x0004
		allowUndo           = 0x0040
		noErrorUI           = 0x0400
		noConnectedElements = 0x2000
		recycleOnDelete     = 0x00080000
		earlyFailure        = 0x00100000
	)
	op := uintptr(unsafe.Pointer(operation))
	result, _, _ = syscall.SyscallN(operation.vtable.setOperationFlags, op, silent|allowUndo|noErrorUI|noConnectedElements|recycleOnDelete|earlyFailure)
	if err := comOperationError("设置回收站选项", result); err != nil {
		return err
	}
	result, _, _ = syscall.SyscallN(operation.vtable.deleteItem, op, uintptr(unsafe.Pointer(item)), 0)
	if err := comOperationError("准备移入回收站", result); err != nil {
		return err
	}
	for _, check := range confirm {
		if err := check(); err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	result, _, _ = syscall.SyscallN(operation.vtable.performOperations, op)
	if err := comOperationError("移入回收站", result); err != nil {
		return err
	}
	var aborted int32
	result, _, _ = syscall.SyscallN(operation.vtable.getAnyOperationsAborted, op, uintptr(unsafe.Pointer(&aborted)))
	if err := comOperationError("复核回收站结果", result); err != nil {
		return err
	}
	if aborted != 0 {
		return errors.New("移入回收站已取消或未完成")
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		return errors.New("无法确认原位置的文件已移除")
	}
	return nil
}
