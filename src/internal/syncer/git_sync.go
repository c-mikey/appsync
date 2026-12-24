package syncer

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/appsync-project/appsync/internal/model"
)

// GitSyncStatus Git 同步执行结果
type GitSyncStatus struct {
	Success   bool   `json:"success"`
	Message   string `json:"message"`
	RepoDir   string `json:"repoDir"`
	RemoteURL string `json:"remoteUrl"`
	SyncedAt  string `json:"syncedAt"`
}

// SyncWithGitHub 将本机清单写入私有同步仓库，并在配置了 GitHub 远程地址时执行 pull --rebase + push
func SyncWithGitHub(ctx context.Context, repoDir, remoteURL string, localManifest model.MachineManifest) GitSyncStatus {
	now := model.NowRFC3339()
	if err := os.MkdirAll(repoDir, 0o755); err != nil {
		return GitSyncStatus{Success: false, Message: "创建本地同步目录失败: " + err.Error(), SyncedAt: now}
	}

	// 初始化本地同步仓库（若尚无 .git）
	gitDir := filepath.Join(repoDir, ".git")
	if _, err := os.Stat(gitDir); os.IsNotExist(err) {
		if remoteURL != "" {
			if out, err := runGit(ctx, filepath.Dir(repoDir), "clone", remoteURL, filepath.Base(repoDir)); err != nil {
				// 若远程是空仓库或无网络，回退为本地 init + remote add
				_, _ = runGit(ctx, repoDir, "init", "-b", "main")
				_, _ = runGit(ctx, repoDir, "remote", "add", "origin", remoteURL)
				_ = out
			}
		} else {
			if _, err := runGit(ctx, repoDir, "init", "-b", "main"); err != nil {
				return GitSyncStatus{Success: false, Message: "初始化本地同步仓库失败: " + err.Error(), RepoDir: repoDir, SyncedAt: now}
			}
		}
	} else if remoteURL != "" {
		// 更新 origin 地址
		if _, err := runGit(ctx, repoDir, "remote", "set-url", "origin", remoteURL); err != nil {
			_, _ = runGit(ctx, repoDir, "remote", "add", "origin", remoteURL)
		}
	}

	// 若配置了远程，先拉取其他设备的最新清单
	if remoteURL != "" {
		_, _ = runGit(ctx, repoDir, "pull", "--rebase", "origin", "main")
	}

	// 保存本机清单
	if _, err := SaveLocalManifest(repoDir, localManifest); err != nil {
		return GitSyncStatus{Success: false, Message: "写入本机清单失败: " + err.Error(), RepoDir: repoDir, RemoteURL: remoteURL, SyncedAt: now}
	}

	// 提交变更（若本机尚未配置全局 git identity，用 AppSync 兜底身份仅作用于同步子仓库）
	_, _ = runGit(ctx, repoDir, "add", ".")
	commitMsg := fmt.Sprintf("sync(%s): update %d apps", localManifest.MachineID, len(localManifest.Apps))
	out, err := runGit(ctx, repoDir, "-c", "user.name=AppSync", "-c", "user.email=appsync@local", "commit", "-m", commitMsg)
	if err != nil && !strings.Contains(out, "nothing to commit") {
		return GitSyncStatus{Success: false, Message: "提交清单失败: " + out, RepoDir: repoDir, RemoteURL: remoteURL, SyncedAt: now}
	}

	if remoteURL == "" {
		return GitSyncStatus{
			Success:   true,
			Message:   "已保存并提交至本地同步库（在设置中填入你的 GitHub 私有仓库地址后即可双机云同步）",
			RepoDir:   repoDir,
			RemoteURL: remoteURL,
			SyncedAt:  now,
		}
	}

	if pushOut, err := runGit(ctx, repoDir, "push", "-u", "origin", "main"); err != nil {
		return GitSyncStatus{
			Success:   false,
			Message:   "本地清单已更新，但推送到 GitHub 失败（请检查仓库权限或网络）：" + pushOut,
			RepoDir:   repoDir,
			RemoteURL: remoteURL,
			SyncedAt:  now,
		}
	}

	return GitSyncStatus{
		Success:   true,
		Message:   fmt.Sprintf("已同步至 GitHub 私有仓库（本机收录 %d 款软件）", len(localManifest.Apps)),
		RepoDir:   repoDir,
		RemoteURL: remoteURL,
		SyncedAt:  now,
	}
}

func runGit(ctx context.Context, dir string, args ...string) (string, error) {
	cctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, "git", args...)
	cmd.Dir = dir
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	err := cmd.Run()
	return strings.TrimSpace(buf.String()), err
}
