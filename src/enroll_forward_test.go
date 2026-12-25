package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestForwardEnrollment(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "中文 文件.exe")
	if err := os.WriteFile(path, []byte("test"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := forwardEnrollment(dir, path); err != nil {
		t.Fatal(err)
	}
	if takeEnrollment(dir) != path || takeEnrollment(dir) != "" {
		t.Fatal("request must be delivered once")
	}
	if enrollmentRequest([]string{"app", "--enroll", "other.txt"}) != "" {
		t.Fatal("invalid request")
	}
}
