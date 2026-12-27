// A windowless installer that can launch a client which outlives it.
package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func main() {
	exe, err := os.Executable()
	if err != nil {
		os.Exit(91)
	}
	dir := filepath.Dir(exe)
	if code := os.Getenv("APPSYNC_TEST_SETUP_CODE"); code != "" {
		n, err := strconv.Atoi(code)
		if err != nil || strings.Join(os.Args[1:], " ") != os.Getenv("APPSYNC_TEST_SETUP_ARGS") {
			os.Exit(92)
		}
		os.Exit(n)
	}
	role := "setup"
	if len(os.Args) == 2 && os.Args[1] == "client" {
		role = "client"
	} else {
		cmd := exec.Command(exe, "client")
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		if err := cmd.Start(); err != nil {
			os.Exit(93)
		}
	}
	if os.WriteFile(filepath.Join(dir, role+".ready"), nil, 0600) != nil {
		os.Exit(94)
	}
	for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if _, err := os.Stat(filepath.Join(dir, role+".release")); err == nil {
			_ = os.WriteFile(filepath.Join(dir, role+".exiting"), nil, 0600)
			return
		}
	}
	os.Exit(95)
}
