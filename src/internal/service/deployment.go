//go:build windows || darwin

package service

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/appsync-project/appsync/internal/installer"
	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/scanner"
)

// This receipt describes the current build installed by AppSync, not the
// original acquisition channel. It grants no authority to install or update.
type deploymentReceipt struct {
	deploymentEvidence
	AppID    string `json:"appId"`
	Version  string `json:"version"`
	Size     int64  `json:"size"`
	Modified int64  `json:"modified"`
	SHA256   string `json:"sha256,omitempty"`
}

type deploymentEvidence struct {
	Channel       string `json:"channel"`
	Operation     string `json:"operation,omitempty"`
	PackageID     string `json:"packageId,omitempty"`
	PackageSHA256 string `json:"packageSha256,omitempty"`
}

// Use the confirmed request and the channel actually used. The rescan may
// suggest a different download. Never retain URLs, share codes or vault names.
func reviewedDeployment(operation string, request model.SourceInfo, task *installer.InstallTask) deploymentEvidence {
	e := deploymentEvidence{Channel: task.Channel, Operation: operation}
	switch task.Channel {
	case "github_release":
		if gitHubRepoPattern.MatchString(request.GitHubRepo) && !strings.Contains(request.GitHubRepo, "..") {
			e.PackageID = request.GitHubRepo
		}
	case "winget", "winget_manifest":
		if packageIDPattern.MatchString(request.WingetID) {
			e.PackageID = request.WingetID
		}
	}
	if len(task.SHA256) == sha256.Size*2 {
		if _, err := hex.DecodeString(task.SHA256); err == nil {
			e.PackageSHA256 = task.SHA256
		}
	}
	return e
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
func (s *AppService) recordDeployment(app model.AppEntry, path string, evidence deploymentEvidence, stagedDigest string) error {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return errors.New("安装后的主程序已不可用，请刷新本机软件")
	}
	digest := entryDigest(path, info)
	if digest == "" || stagedDigest != "" && digest != stagedDigest {
		return errors.New("主程序与核对的文件不一致，无法确认安装结果")
	}
	if evidence.Channel == "" {
		return nil
	}
	rows, err := s.readDeployments()
	if err != nil || rows == nil {
		return nil
	}
	rows[deploymentKey(path)] = deploymentReceipt{AppID: app.AppID, Version: app.Version, Size: info.Size(),
		Modified: info.ModTime().UnixNano(), deploymentEvidence: evidence, SHA256: digest}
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
		setDeploymentSignal(&next.Manifest.Apps[idx], evidence)
		s.lastScan = &next
	}
	return nil
}

func setDeploymentSignal(app *model.AppEntry, evidence deploymentEvidence) {
	signals := slices.DeleteFunc(slices.Clone(app.ExactSignals), func(signal string) bool {
		return strings.HasPrefix(signal, "verified_deployment:") || strings.HasPrefix(signal, "deployment_operation:") ||
			strings.HasPrefix(signal, "deployment_package:")
	})
	signals = append(signals, "verified_deployment:"+evidence.Channel)
	if evidence.Operation == "install" || evidence.Operation == "update" {
		signals = append(signals, "deployment_operation:"+evidence.Operation)
	}
	if evidence.PackageID != "" {
		signals = append(signals, "deployment_package:"+evidence.PackageID)
	}
	app.ExactSignals = signals
}

func (s *AppService) applyDeployments(apps []model.AppEntry, meta map[string]scanner.LocalAppMeta) {
	rows, err := s.readDeployments()
	if err != nil || len(rows) == 0 {
		return
	}
	for i := range apps {
		app := &apps[i]
		if evidence := verifiedDeployment(rows, *app, meta[app.AppID].RawExePath); evidence.Channel != "" {
			setDeploymentSignal(app, evidence)
		}
	}
}

func verifiedDeployment(rows map[string]deploymentReceipt, app model.AppEntry, path string) deploymentEvidence {
	if path == "" || app.LocationUnavailable {
		return deploymentEvidence{}
	}
	receipt, ok := rows[deploymentKey(path)]
	if !ok || receipt.AppID != app.AppID || receipt.Version != app.Version || receipt.SHA256 == "" {
		return deploymentEvidence{}
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() != receipt.Size || info.ModTime().UnixNano() != receipt.Modified {
		return deploymentEvidence{}
	}
	if entryDigest(path, info) != receipt.SHA256 {
		return deploymentEvidence{}
	}
	return receipt.deploymentEvidence
}
