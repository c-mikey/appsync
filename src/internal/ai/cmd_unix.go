//go:build !windows

package ai

import "os/exec"

func hideWindow(_ *exec.Cmd) {}
