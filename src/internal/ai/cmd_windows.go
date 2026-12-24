//go:build windows

package ai

import (
	"os/exec"
	"syscall"
)

func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
}

func findBinaryPlatform(candidates []string) (string, string) {
	return findBinaryWindows(candidates)
}
