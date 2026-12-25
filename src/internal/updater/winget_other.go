//go:build !windows

package updater

import (
	"context"

	"github.com/appsync-project/appsync/internal/model"
)

func checkWingetLatest(_ context.Context, app model.AppEntry, now string) UpdateInfo {
	return UpdateInfo{AppID: app.AppID, DisplayName: app.DisplayName, CurrentVersion: app.Version, CheckedAt: now, Message: "WinGet 仅在 Windows 上可用"}
}
