//go:build windows || darwin

package uninstaller

import (
	"errors"
	"os"

	"github.com/appsync-project/appsync/internal/model"
)

type UninstallPlan struct {
	AppID                string            `json:"appId"`
	DisplayName          string            `json:"displayName"`
	InstallKind          model.InstallKind `json:"installKind"`
	HasUninstaller       bool              `json:"hasUninstaller"`
	UninstallCmd         string            `json:"uninstallCmd,omitempty"`
	QuietUninstaller     bool              `json:"quietUninstaller,omitempty"`
	InstallDir           string            `json:"installDir,omitempty"`
	MSIXFamily           string            `json:"msixFamily,omitempty"`
	RecommendedFlow      string            `json:"recommendedFlow"`
	UnavailableReason    string            `json:"unavailableReason,omitempty"`
	CanOpenInstalledApps bool              `json:"canOpenInstalledApps,omitempty"`
	ConfirmationID       string            `json:"confirmationId,omitempty"`
	Version              string            `json:"version,omitempty"`
	InstallScope         string            `json:"installScope,omitempty"`
}

var errChangedInstallation = errors.New("安装目标已变化或无法复核，请刷新软件清单后重新确认")

// ErrMissingUninstaller allows a repair suggestion only for a missing or
// inaccessible file, never for an installation that changed during review.
var ErrMissingUninstaller = errors.New("登记的卸载程序文件不存在或无法访问")

func sameExecutable(expected, current os.FileInfo) bool {
	return expected != nil && current != nil && (targetSnapshot{file: expected}).matches(targetSnapshot{file: current})
}
