//go:build windows || darwin

package service

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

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

func (s *AppService) recordDeployment(app model.AppEntry, path, channel string) {
	if path == "" || channel == "" {
		return
	}
	info, err := os.Stat(path)
	if err != nil {
		return
	}
	rows, err := s.readDeployments()
	if err != nil || rows == nil {
		return
	}
	rows[deploymentKey(path)] = deploymentReceipt{app.AppID, app.Version, info.Size(), info.ModTime().UnixNano(), channel}
	// A read-only data directory must not turn a verified installation into a
	// failure. On the next scan, absent receipts simply provide no evidence.
	_ = writePrivateJSON(filepath.Join(s.store.DataDir(), "deployments.json"), rows)
}

func (s *AppService) applyDeployments(apps []model.AppEntry, meta map[string]scanner.LocalAppMeta) {
	rows, err := s.readDeployments()
	if err != nil || len(rows) == 0 {
		return
	}
	for i := range apps {
		app := &apps[i]
		path := meta[app.AppID].RawExePath
		if path == "" || app.LocationUnavailable {
			continue
		}
		receipt, ok := rows[deploymentKey(path)]
		if !ok || receipt.AppID != app.AppID || receipt.Version != app.Version {
			continue
		}
		info, err := os.Stat(path)
		if err == nil && info.Size() == receipt.Size && info.ModTime().UnixNano() == receipt.Modified {
			app.ExactSignals = append(app.ExactSignals, "verified_deployment:"+receipt.Channel)
		}
	}
}
