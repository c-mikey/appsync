package updater

import (
	"context"

	"github.com/appsync-project/appsync/internal/installer"
	"github.com/appsync-project/appsync/internal/model"
)

func checkWingetLatest(ctx context.Context, app model.AppEntry, now string) UpdateInfo {
	info := UpdateInfo{AppID: app.AppID, DisplayName: app.DisplayName, CurrentVersion: app.Version, CheckedAt: now}
	latest, err := installer.AvailableWingetUpgrade(ctx, app.Source.WingetID, app.Version)
	if err != nil {
		info.Failed = true
		info.Message = err.Error()
		return info
	}
	info.LatestVersion = latest
	info.Message = "WinGet 暂无可用升级"
	return info
}
