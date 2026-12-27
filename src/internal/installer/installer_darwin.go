package installer

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/appsync-project/appsync/internal/netutil"
	"github.com/appsync-project/appsync/internal/peer"
)

// Windows launcher registrations cannot be validated on macOS.
func (CatalogPackage) VerifyLauncherVersion(context.Context, CatalogTarget, string) bool {
	return false
}

// ResolveWingetVersion reports the Windows-only catalog as unavailable.
func ResolveWingetVersion(context.Context, string, string) (string, error) {
	return "", errors.New("WinGet 仅在 Windows 上可用")
}

func (j installJob) execute(p *peer.PairedPeerInfo) installResult {
	switch j.channel {
	case "lan_peer":
		return j.transferPeerPackage(p)
	case "private_vault":
		return j.restoreMacVault()
	case "github_release":
		if !j.sourceCanAutoInstall() {
			return installResult{status: StatusUnverified, message: "GitHub 来源尚未确认或已被锁定"}
		}
		file, cleanup, err := j.getConfirmedGitHubPackage()
		if err != nil {
			return installationIssue(err)
		}
		return j.installMacReleasePackage(file, cleanup)
	case "homebrew":
		if !j.sourceCanAutoInstall() || j.version != "" {
			return installResult{status: StatusUnverified, message: "Homebrew Cask 无法固定到已选版本，请手动确认"}
		}
		return j.installHomebrew(strings.TrimPrefix(j.app.Source.WingetID, "brew:"))
	case "website":
		return j.openWebsite()
	default:
		return failedInstallation(errors.New("所选安装渠道在当前 macOS 设备上不可用"))
	}
}

func (j installJob) installPeerArchive(file string) installResult {
	return j.installBundleArchive("lan_peer", file, true)
}

var homebrewCask = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+@-]*$`)

func (j installJob) installHomebrew(cask string) installResult {
	if !homebrewCask.MatchString(cask) {
		return failedInstallation(errors.New("Homebrew Cask 标识无效"))
	}
	brew := "/opt/homebrew/bin/brew"
	if runtime.GOARCH != "arm64" {
		brew = "/usr/local/bin/brew"
	}
	if _, err := os.Stat(brew); err != nil {
		return failedInstallation(errors.New("未找到适用于当前架构的 Homebrew"))
	}
	j.progress("homebrew", StatusInstalling, 45, "正在通过 Homebrew 安装 "+cask)
	action := "install"
	if exec.CommandContext(j.ctx, brew, "list", "--cask", cask).Run() == nil {
		action = "upgrade"
	}
	if result := j.checkAuthorization(); result.status != "" {
		return result
	}
	if err := j.beginApply(); err != nil {
		return failedInstallation(err)
	}
	if out, err := exec.Command(brew, action, "--cask", cask).CombinedOutput(); err != nil {
		return failedInstallation(fmt.Errorf("Homebrew 操作失败：%w（%s）", err, outputExcerpt(out)))
	}
	return completedInstallation("Homebrew 安装程序已结束")
}

func (j installJob) restoreMacVault() installResult {
	file, cleanup, err := j.getVaultPackage()
	if err != nil {
		return installationIssue(err)
	}
	defer cleanup()
	if !strings.EqualFold(filepath.Ext(file), ".zip") {
		return installResult{status: StatusUnverified, message: "私有备份的附件类型需要手动确认"}
	}
	return j.installBundleArchive("private_vault", file, true)
}

func (j installJob) installMacReleasePackage(file string, cleanup func()) installResult {
	retain := false
	defer func() {
		if !retain {
			cleanup()
		}
	}()
	const channel = "github_release"
	switch j.githubPackage.Kind {
	case GitHubPackagePortable:
		return j.installBundleArchive(channel, file, false)
	case GitHubPackageDiskImage:
		return j.installDMG(file)
	case GitHubPackageInstaller:
		if j.targetDir != "" {
			return installResult{status: StatusUnverified, message: "所选版本需要手动使用 macOS 安装向导，无法自动替换当前入口"}
		}
		retain = true
		return j.openMacInstaller(file, "安装包 SHA-256 已核验")
	}
	return failedInstallation(errors.New("不支持的 macOS 安装包类型"))
}

func platformReleaseAsset(_, _ string, assets []netutil.GitHubAsset, arch string, portableOnly bool) netutil.GitHubAsset {
	return bestMacAsset(assets, arch, portableOnly)
}

func (j installJob) openMacInstaller(file, note string) installResult {
	if result := j.checkAuthorization(); result.status != "" {
		return result
	}
	if j.targetDir == "" && j.ctx.Err() == nil {
		if err := j.beginApply(); err != nil {
			return failedInstallation(err)
		}
		if err := exec.CommandContext(j.ctx, "open", file).Run(); err == nil {
			return installResult{status: StatusUnverified, message: note + "。已打开安装向导，请手动完成"}
		}
	}
	return installResult{status: StatusUnverified, message: note + "。请手动检查安装包：" + file}
}

func (j installJob) installDMG(file string) installResult {
	j.progress("github_release", StatusInstalling, 87, "正在读取已核验的 DMG")
	mount, err := os.MkdirTemp(j.manager.downloadRoot, ".appsync-mount-")
	if err != nil {
		return failedInstallation(err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_ = exec.CommandContext(ctx, "hdiutil", "detach", "-quiet", mount).Run()
		_ = os.Remove(mount)
	}()
	if err := exec.CommandContext(j.ctx, "hdiutil", "attach", "-readonly", "-nobrowse", "-quiet", "-mountpoint", mount, file).Run(); err != nil {
		return failedInstallation(fmt.Errorf("DMG 挂载失败：%w", err))
	}
	return j.installMacBundle(mount, false)
}

func (j installJob) installBundleArchive(channel, file string, contentsOnly bool) installResult {
	j.progress(channel, StatusInstalling, 88, "正在暂存并检查 macOS 应用包")
	reader, err := zip.OpenReader(file)
	if err != nil {
		return failedInstallation(err)
	}
	err = validateArchive(j.ctx, reader.File, !contentsOnly)
	reader.Close()
	if err != nil {
		return failedInstallation(err)
	}
	stage, err := os.MkdirTemp(j.manager.downloadRoot, "app-")
	if err != nil {
		return failedInstallation(err)
	}
	defer os.RemoveAll(stage)
	bundleDir := stage
	if contentsOnly {
		name := filepath.Base(j.app.ExeName)
		if !strings.EqualFold(filepath.Ext(name), ".app") {
			return failedInstallation(errors.New("配对包或私有备份缺少 macOS 应用包名称"))
		}
		bundleDir = filepath.Join(stage, safeFileName(name))
		if err := os.Mkdir(bundleDir, 0o755); err != nil {
			return failedInstallation(err)
		}
		err = unpackArchive(j.ctx, file, bundleDir)
	} else {
		err = exec.CommandContext(j.ctx, "ditto", "-x", "-k", file, bundleDir).Run()
	}
	if err != nil {
		return failedInstallation(fmt.Errorf("无法解压 macOS 应用包：%w", err))
	}
	if channel == "lan_peer" {
		if err := exec.CommandContext(j.ctx, "codesign", "--verify", "--deep", "--strict", bundleDir).Run(); err != nil {
			return failedInstallation(fmt.Errorf("直传包未通过 macOS 应用完整性检查：%w", err))
		}
	}
	return j.installMacBundle(stage, contentsOnly)
}

func (j installJob) installMacBundle(source string, contentsOnly bool) installResult {
	bundle, err := chooseMacBundle(j.ctx, source, j.app.ExeName, j.app.DisplayName)
	if err != nil {
		return failedInstallation(err)
	}
	bundleID, err := inspectMacBundle(j.ctx, bundle)
	if err != nil {
		return failedInstallation(err)
	}
	dest := j.targetDir
	if dest == "" {
		parent, err := preferredMacAppDir()
		if err != nil {
			return failedInstallation(err)
		}
		dest = filepath.Join(parent, filepath.Base(bundle))
	} else {
		info, err := os.Lstat(dest)
		if !filepath.IsAbs(dest) || !strings.EqualFold(filepath.Ext(dest), ".app") || err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return failedInstallation(errors.New("原 macOS 应用包路径已变更，请重扫"))
		}
		previousID, err := inspectMacBundle(j.ctx, dest)
		if err != nil || previousID != bundleID {
			return failedInstallation(errors.New("macOS 应用包标识与旧版不一致"))
		}
	}
	stage, err := os.MkdirTemp(filepath.Dir(dest), ".appsync-stage-")
	if err != nil {
		return failedInstallation(err)
	}
	defer os.RemoveAll(stage)
	next := filepath.Join(stage, filepath.Base(dest))
	if err := exec.CommandContext(j.ctx, "ditto", bundle, next).Run(); err != nil {
		return failedInstallation(fmt.Errorf("无法暂存 macOS 应用：%w", err))
	}
	if _, err := inspectMacBundle(j.ctx, next); err != nil {
		return failedInstallation(err)
	}
	if result := j.checkAuthorization(); result.status != "" {
		return result
	}
	if err := j.beginApply(); err != nil {
		return failedInstallation(err)
	}
	backup, err := deployInstallDirectory(j.ctx, next, dest, j.targetDir != "")
	if err != nil {
		var recovery *installRecoveryError
		if errors.As(err, &recovery) {
			return installResult{status: StatusUnverified, message: recovery.Error()}
		}
		return failedInstallation(err)
	}
	j.change(func(task *InstallTask) { task.TargetPath = dest })
	message := "macOS 应用包已部署"
	if contentsOnly {
		message = "已部署恢复的 macOS 应用包"
	}
	result := completedInstallation(message)
	if backup != nil {
		result.finishVerification = func(verified bool) string {
			if !verified {
				return "旧版可在此找回：" + backup.path
			}
			if err := backup.discard(); err != nil {
				return "旧备份未能完全清理，请检查：" + filepath.Dir(backup.path)
			}
			return ""
		}
	}
	return result
}

func chooseMacBundle(ctx context.Context, root, exeName, displayName string) (string, error) {
	var bundles []string
	var matches []string
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if !entry.IsDir() {
			return nil
		}
		name := entry.Name()
		if name == "__MACOSX" {
			return filepath.SkipDir
		}
		if strings.EqualFold(filepath.Ext(name), ".app") {
			bundles = append(bundles, path)
			if strings.EqualFold(name, exeName) || strings.EqualFold(name, displayName+".app") {
				matches = append(matches, path)
			}
			return filepath.SkipDir
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if len(matches) == 1 {
		return matches[0], nil
	}
	if len(bundles) == 1 {
		return bundles[0], nil
	}
	return "", errors.New("未找到唯一的 macOS 应用包")
}

func inspectMacBundle(ctx context.Context, bundle string) (string, error) {
	plist := filepath.Join(bundle, "Contents", "Info.plist")
	out, err := exec.CommandContext(ctx, "plutil", "-extract", "CFBundleIdentifier", "raw", "-o", "-", plist).Output()
	id := strings.TrimSpace(string(out))
	if err != nil || id == "" {
		return "", errors.New("macOS 应用缺少有效的包标识")
	}
	out, err = exec.CommandContext(ctx, "plutil", "-extract", "CFBundleExecutable", "raw", "-o", "-", plist).Output()
	name := strings.TrimSpace(string(out))
	if err != nil || !filepath.IsLocal(name) || filepath.Base(name) != name {
		return "", errors.New("macOS 应用缺少有效的启动入口")
	}
	executable, err := os.Lstat(filepath.Join(bundle, "Contents", "MacOS", name))
	if err != nil || !executable.Mode().IsRegular() || executable.Mode().Perm()&0o111 == 0 {
		return "", errors.New("macOS 应用的启动文件不存在或不可执行")
	}
	return id, nil
}

func preferredMacAppDir() (string, error) {
	if test, err := os.MkdirTemp("/Applications", ".appsync-write-"); err == nil {
		_ = os.Remove(test)
		return "/Applications", nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(home, "Applications")
	return dir, os.MkdirAll(dir, 0o755)
}

func openURLInBrowser(ctx context.Context, url string) error {
	return exec.CommandContext(ctx, "open", url).Run()
}
