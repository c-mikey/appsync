package syncer

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/appsync-project/appsync/internal/model"
)

type GitSyncStatus struct {
	Success   bool   `json:"success"`
	Message   string `json:"message"`
	RepoDir   string `json:"repoDir"`
	RemoteURL string `json:"remoteUrl"`
	SyncedAt  string `json:"syncedAt"`
}

var cloudSyncMu sync.Mutex

// SyncWithGitHub expects a directory reserved for cloud synchronization.
func SyncWithGitHub(ctx context.Context, repoDir, remoteURL string, localManifest model.MachineManifest) GitSyncStatus {
	cloudSyncMu.Lock()
	defer cloudSyncMu.Unlock()

	status := GitSyncStatus{RepoDir: repoDir, SyncedAt: model.NowRFC3339()}
	fail := func(message string) GitSyncStatus {
		status.Message = message
		return status
	}
	id := localManifest.MachineID
	if !ValidMachineID(id) {
		return fail("本机设备标识无效")
	}
	if err := os.MkdirAll(repoDir, 0o755); err != nil {
		return fail("创建云同步目录失败")
	}
	if _, err := os.Stat(filepath.Join(repoDir, ".git")); errors.Is(err, os.ErrNotExist) {
		if remoteURL == "" {
			if _, err := runGit(ctx, repoDir, "init", "-b", "main"); err != nil {
				return fail("初始化本地同步仓库失败")
			}
		} else if _, err := runGit(ctx, filepath.Dir(repoDir), "clone", "--", remoteURL, filepath.Base(repoDir)); err != nil {
			return fail("无法克隆云仓，请检查网络、地址及 Git 登录权限")
		}
	} else if err != nil {
		return fail("读取云仓目录失败")
	}
	branch, err := runGit(ctx, repoDir, "symbolic-ref", "--short", "HEAD")
	if err != nil {
		return fail("无法确定云仓分支")
	}
	if remoteURL != "" {
		origin, err := runGit(ctx, repoDir, "config", "--get", "remote.origin.url")
		if err != nil || origin != remoteURL {
			return fail("云仓地址与当前同步目录不符")
		}
		if _, err := runGit(ctx, repoDir, "fetch", "origin"); err != nil {
			return fail("无法从云仓获取最新清单")
		}
		remoteRef := "refs/remotes/origin/" + branch
		if _, err := runGit(ctx, repoDir, "show-ref", "--verify", "--quiet", remoteRef); err == nil {
			if _, err := runGit(ctx, repoDir, "merge-base", "--is-ancestor", remoteRef, "HEAD"); err != nil {
				if _, err := runGit(ctx, repoDir, "rebase", remoteRef); err != nil {
					_, _ = runGit(context.Background(), repoDir, "rebase", "--abort")
					return fail("云仓与本地清单更新冲突，已保留本地内容")
				}
			}
		}
	}

	shared := ShareableManifest(localManifest)
	if _, err := SaveLocalManifest(repoDir, shared); err != nil {
		return fail("写入本机清单失败")
	}
	paths := []string{"schema-version.json", "machines/" + id + ".json"}
	if _, err := runGit(ctx, repoDir, append([]string{"add", "--"}, paths...)...); err != nil {
		return fail("暂存本机清单失败")
	}
	if _, err := runGit(ctx, repoDir, append([]string{"diff", "--cached", "--quiet", "--"}, paths...)...); err != nil {
		args := []string{"-c", "user.name=AppSync", "-c", "user.email=appsync@local", "commit", "--only", "-m", fmt.Sprintf("sync(%s): update %d apps", id, len(shared.Apps)), "--"}
		if _, err := runGit(ctx, repoDir, append(args, paths...)...); err != nil {
			return fail("提交本机清单失败")
		}
	}
	if remoteURL != "" {
		if _, err := runGit(ctx, repoDir, "push", "-u", "origin", branch); err != nil {
			return fail("本机清单已保存，推送云仓失败，请检查仓库权限、网络或分支状态")
		}
		status.Message = fmt.Sprintf("已同步本机获准分享的 %d 款软件", len(shared.Apps))
	} else {
		status.Message = "已保存并提交至本地同步库"
	}
	status.Success = true
	return status
}

func runGit(ctx context.Context, dir string, args ...string) (string, error) {
	cctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, "git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	err := cmd.Run()
	return strings.TrimSpace(buf.String()), err
}
