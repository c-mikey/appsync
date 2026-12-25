//go:build !windows

package main

import (
	"os"
	"path/filepath"
	"syscall"
)

// acquireSingleInstance 在 macOS/Linux 上通过 flock 确保单实例运行
func acquireSingleInstance(dataDir string) (func(), bool) {
	_ = os.MkdirAll(dataDir, 0o755)
	lockPath := filepath.Join(dataDir, "appsync.lock")
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return func() {}, true
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		return func() {}, false
	}
	return func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
	}, true
}
