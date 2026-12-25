package main

import (
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Only accept local EXE previews. The user still confirms enrollment in the UI.
func enrollmentRequest(args []string) string {
	for i := 1; i+1 < len(args); i++ {
		if args[i] != "--enroll" {
			continue
		}
		p := filepath.Clean(args[i+1])
		if !filepath.IsAbs(p) || strings.HasPrefix(p, `\\`) || !strings.EqualFold(filepath.Ext(p), ".exe") {
			return ""
		}
		if st, err := os.Lstat(p); err == nil && st.Mode().IsRegular() {
			return p
		}
	}
	return ""
}

func forwardEnrollment(dir, path string) error {
	tmp, err := os.CreateTemp(dir, ".enroll-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.WriteString(path)
	closeErr := tmp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(tmp.Name(), filepath.Join(dir, ".enroll-request"))
}

func takeEnrollment(dir string) string {
	p := filepath.Join(dir, ".enroll-request")
	info, err := os.Lstat(p)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 32768 {
		return ""
	}
	content, err := os.ReadFile(p)
	if err != nil || os.Remove(p) != nil || time.Since(info.ModTime()) > time.Minute {
		return ""
	}
	return enrollmentRequest([]string{"appsync", "--enroll", string(content)})
}
