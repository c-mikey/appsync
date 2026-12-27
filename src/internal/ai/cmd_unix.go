//go:build !windows

package ai

import "os/exec"

func hideWindow(_ *exec.Cmd) {}

func launchPath(_ ProviderKind, path string) (string, []string, error) {
	return path, nil, nil
}
