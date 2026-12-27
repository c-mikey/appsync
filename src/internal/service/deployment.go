//go:build windows || darwin

package service

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/scanner"
)

// This receipt describes the current build installed by AppSync, not the
// original acquisition channel. It grants no authority to install or update.
type deploymentReceipt struct {
	AppID    string `json:"appId"`
	Version  string `json:"version"`
	Size     int64  `json:"size"`
	Modified int64  `json:"modified"`
	Channel  string `json:"channel"`
	SHA256   string `json:"sha256,omitempty"`
}

// A replacement can preserve a file's length and modification time. Tie the
// receipt to the bytes of the verified entry and reject a concurrent change.
func entryDigest(path string, info os.FileInfo) string {
	file, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer file.Close()
	matches := func(current os.FileInfo, err error) bool {
		return err == nil && current.Mode().IsRegular() && os.SameFile(info, current) &&
			current.Size() == info.Size() && current.ModTime().Equal(info.ModTime())
	}
	if !matches(file.Stat()) {
		return ""
	}
	digest := sha256.New()
	if n, err := io.Copy(digest, file); err != nil || n != info.Size() || !matches(file.Stat()) || !matches(os.Stat(path)) {
		return ""
	}
	return fmt.Sprintf("%x", digest.Sum(nil))
}

func deploymentKey(path string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(localPathKey(path))))
}

func (s *AppService) readDeployments() (map[string]deploymentReceipt, error) {
	data, err := os.ReadFile(filepath.Join(s.store.DataDir(), "deployments.json"))
	if os.IsNotExist(err) {
		return make(map[string]deploymentReceipt), nil
	}
	if err != nil {
		return nil, err
	}
	var rows map[string]deploymentReceipt
	err = json.Unmarshal(data, &rows)
	return rows, err
}

// Compare staged and deployed bytes even if the receipt store is unavailable.
// Writing a receipt is optional. Verifying the entry is not.
func (s *AppService) recordDeployment(app model.AppEntry, path, channel, stagedDigest string) error {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return errors.New("安装后的主程序已不可用，请刷新本机软件")
	}
	digest := entryDigest(path, info)
	if digest == "" || stagedDigest != "" && digest != stagedDigest {
		return errors.New("主程序与核对的文件不一致，无法确认安装结果")
	}
	if channel == "" {
		return nil
	}
	rows, err := s.readDeployments()
	if err != nil || rows == nil {
		return nil
	}
	rows[deploymentKey(path)] = deploymentReceipt{AppID: app.AppID, Version: app.Version, Size: info.Size(),
		Modified: info.ModTime().UnixNano(), Channel: channel, SHA256: digest}
	if err := writePrivateJSON(filepath.Join(s.store.DataDir(), "deployments.json"), rows); err != nil {
		return nil
	}

	// Do not mutate a snapshot already being read by the UI or a peer. A
	// receipt is evidence about this build, never a change to its source.
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := s.appIndexLocked(app.AppID)
	if idx >= 0 && s.localMeta[app.AppID].RawExePath == path && appIdentity(&s.lastScan.Manifest.Apps[idx]) == appIdentity(&app) {
		next := *s.lastScan
		next.Manifest.Apps = slices.Clone(next.Manifest.Apps)
		setDeploymentSignal(&next.Manifest.Apps[idx], channel)
		s.lastScan = &next
	}
	return nil
}

func setDeploymentSignal(app *model.AppEntry, channel string) {
	signals := slices.DeleteFunc(slices.Clone(app.ExactSignals), func(signal string) bool {
		return strings.HasPrefix(signal, "verified_deployment:")
	})
	app.ExactSignals = append(signals, "verified_deployment:"+channel)
}

func (s *AppService) applyDeployments(apps []model.AppEntry, meta map[string]scanner.LocalAppMeta) {
	rows, err := s.readDeployments()
	if err != nil || len(rows) == 0 {
		return
	}
	for i := range apps {
		app := &apps[i]
		if channel := verifiedDeploymentChannel(rows, *app, meta[app.AppID].RawExePath); channel != "" {
			setDeploymentSignal(app, channel)
		}
	}
}

func verifiedDeploymentChannel(rows map[string]deploymentReceipt, app model.AppEntry, path string) string {
	if path == "" || app.LocationUnavailable {
		return ""
	}
	receipt, ok := rows[deploymentKey(path)]
	if !ok || receipt.AppID != app.AppID || receipt.Version != app.Version || receipt.SHA256 == "" {
		return ""
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() != receipt.Size || info.ModTime().UnixNano() != receipt.Modified {
		return ""
	}
	if entryDigest(path, info) != receipt.SHA256 {
		return ""
	}
	return receipt.Channel
}
