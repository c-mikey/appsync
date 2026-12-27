//go:build windows || darwin

package selfupdate

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

const updateStagePrefix = ".appsync-update-"

type updateHandoff struct {
	target, stage, token string
}

func (h updateHandoff) backup() string  { return h.target + ".old" }
func (h updateHandoff) pending() string { return h.target + ".update-pending" }
func (h updateHandoff) ready() string   { return filepath.Join(h.stage, "ready-"+h.token) }

func reserveUpdateHandoff(target, stage string) (updateHandoff, error) {
	h := updateHandoff{target: target, stage: stage, token: rand.Text()}
	if _, err := os.Lstat(h.backup()); !os.IsNotExist(err) {
		return updateHandoff{}, fmt.Errorf("上次更新的备份仍保留在 %s，请核对后重试", h.backup())
	}
	f, err := os.OpenFile(h.pending(), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return updateHandoff{}, fmt.Errorf("无法保留本次更新的恢复记录：%w", err)
	}
	_, writeErr := io.WriteString(f, filepath.Base(stage)+"\n"+h.token+"\n")
	closeErr := f.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		_ = os.Remove(h.pending())
		return updateHandoff{}, err
	}
	return h, nil
}

func (h updateHandoff) discardPending() {
	if pending := readUpdateHandoff(h.target); pending == h {
		_ = os.Remove(h.pending())
	}
}

func readUpdateHandoff(target string) updateHandoff {
	path := target + ".update-pending"
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 256 {
		return updateHandoff{}
	}
	f, err := os.Open(path)
	if err != nil {
		return updateHandoff{}
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 257))
	if err != nil || len(data) > 256 {
		return updateHandoff{}
	}
	name, token, ok := strings.Cut(strings.TrimSuffix(string(data), "\n"), "\n")
	if !ok || !strings.HasPrefix(name, updateStagePrefix) || !filepath.IsLocal(name) || filepath.Base(name) != name ||
		len(token) != 26 || strings.ContainsAny(token, "./\\:\r\n") {
		return updateHandoff{}
	}
	return updateHandoff{target: target, stage: filepath.Join(filepath.Dir(target), name), token: token}
}

// MarkRestartReady is called once the new instance is ready to serve the user.
func MarkRestartReady() {
	h := restartLaunch()
	if h.target == "" {
		return
	}
	if f, err := os.OpenFile(h.ready(), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600); err == nil {
		_ = f.Close()
	}
}

// IsRestartLaunch identifies an update launch whose preceding process has exited.
func IsRestartLaunch() bool { return restartLaunch().target != "" }

func restartLaunch() updateHandoff {
	ready := os.Getenv("APPSYNC_UPDATE_READY")
	target := runningUpdateTarget()
	if ready == "" || target == "" {
		return updateHandoff{}
	}
	h := readUpdateHandoff(target)
	if h.target == "" || (h.ready() != ready && !(runtime.GOOS == "windows" && strings.EqualFold(h.ready(), ready))) {
		return updateHandoff{}
	}
	stage, err := os.Lstat(h.stage)
	if err != nil || !stage.IsDir() {
		return updateHandoff{}
	}
	return h
}

// Legacy updates had no pending record. A current update never discards its
// backup at process startup, before the replacement has reported readiness.
func cleanupPreviousUpdate(target string, removeBackup func(string) error) {
	if target == "" || IsRestartLaunch() {
		return
	}
	h := readUpdateHandoff(target)
	if h.target == "" {
		if _, err := os.Lstat(target + ".update-pending"); os.IsNotExist(err) {
			_ = removeBackup(target + ".old")
		}
		return
	}
	ready, err := os.Lstat(h.ready())
	if err != nil || !ready.Mode().IsRegular() {
		return
	}
	if err := removeBackup(h.backup()); err != nil && !os.IsNotExist(err) {
		return
	}
	h.discardPending()
	_ = os.Remove(h.ready())
	_ = os.Remove(h.stage)
}
