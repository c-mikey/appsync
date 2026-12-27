//go:build darwin

package uninstaller

import (
	"context"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

func macLaunchAgentMatches(ctx context.Context, path, bundle string) bool {
	if !strings.EqualFold(filepath.Ext(path), ".plist") {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	data, err := exec.CommandContext(ctx, "/usr/bin/plutil", "-convert", "json", "-o", "-", path).Output()
	return err == nil && macLaunchAgentTargetsBundle(data, bundle)
}

func macLaunchAgentTargetsBundle(data []byte, bundle string) bool {
	var agent struct {
		Program          *string
		ProgramArguments []string
	}
	if json.Unmarshal(data, &agent) != nil {
		return false
	}
	var executable string
	if agent.Program != nil {
		executable = *agent.Program
	} else if len(agent.ProgramArguments) > 0 {
		executable = agent.ProgramArguments[0]
	}
	return filepath.IsAbs(executable) && filepath.Clean(executable) == executable && strings.HasPrefix(executable, bundle+"/")
}
