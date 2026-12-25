//go:build windows

package main

import (
	"syscall"
	"unsafe"
)

var (
	kernel32DLL         = syscall.NewLazyDLL("kernel32.dll")
	user32DLL           = syscall.NewLazyDLL("user32.dll")
	procCreateMutexW    = kernel32DLL.NewProc("CreateMutexW")
	procFindWindowW     = user32DLL.NewProc("FindWindowW")
	procShowWindow      = user32DLL.NewProc("ShowWindow")
	procSetForeground   = user32DLL.NewProc("SetForegroundWindow")
)

const (
	errAlreadyExists = 183
	swRestore        = 9
)

// acquireSingleInstance 确保同一时间仅运行一个 AppSync 实例；若已有实例在托盘或后台运行，自动唤起其主窗口并返回 false
func acquireSingleInstance(_ string) (func(), bool) {
	namePtr, err := syscall.UTF16PtrFromString("Local\\AppSync_SingleInstance_Mutex_V1")
	if err != nil {
		return func() {}, true
	}
	h, _, callErr := procCreateMutexW.Call(0, 0, uintptr(unsafe.Pointer(namePtr)))
	if h == 0 {
		return func() {}, true
	}
	if errno, ok := callErr.(syscall.Errno); ok && errno == errAlreadyExists {
		_ = syscall.CloseHandle(syscall.Handle(h))
		bringExistingWindowToFront()
		return func() {}, false
	}
	return func() {
		_ = syscall.CloseHandle(syscall.Handle(h))
	}, true
}

func bringExistingWindowToFront() {
	titlePtr, err := syscall.UTF16PtrFromString("AppSync")
	if err != nil {
		return
	}
	hwnd, _, _ := procFindWindowW.Call(0, uintptr(unsafe.Pointer(titlePtr)))
	if hwnd != 0 {
		_, _, _ = procShowWindow.Call(hwnd, swRestore)
		_, _, _ = procSetForeground.Call(hwnd)
	}
}
