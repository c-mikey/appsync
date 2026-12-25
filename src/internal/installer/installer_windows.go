package installer

import (
	"context"
	"debug/pe"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"github.com/appsync-project/appsync/internal/netutil"
	"github.com/appsync-project/appsync/internal/peer"
	"golang.org/x/sys/windows"
)

func (j installJob) execute(p *peer.PairedPeerInfo) installResult {
	switch j.channel {
	case "lan_peer":
		return j.transferPeerPackage(p)
	case "private_vault":
		return j.restoreVault()
	case "github_release":
		if !j.sourceCanAutoInstall() {
			return installResult{status: StatusUnverified, message: "GitHub 来源尚未确认或已被锁定"}
		}
		file, cleanup, err := j.getConfirmedGitHubPackage()
		if err != nil {
			return installationIssue(err)
		}
		defer cleanup()
		switch j.githubPackage.Kind {
		case GitHubPackagePortable:
			return j.installArchive("github_release", file)
		case GitHubPackageInstaller:
			return j.runInstaller("github_release", file)
		}
		return failedInstallation(errors.New("所选附件类型不适用于 Windows"))
	case "winget":
		if !j.sourceCanAutoInstall() || j.targetDir != "" {
			return installResult{status: StatusUnverified, message: "无法按当前方案通过 Winget 覆盖原入口"}
		}
		return j.installWinget()
	case "website":
		return j.openWebsite()
	default:
		return failedInstallation(errors.New("所选安装渠道在当前 Windows 设备上不可用"))
	}
}

func (j installJob) installPeerArchive(file string) installResult {
	return j.installArchive("lan_peer", file)
}

func (j installJob) restoreVault() installResult {
	file, cleanup, err := j.getVaultPackage()
	if err != nil {
		return installationIssue(err)
	}
	defer cleanup()
	if !strings.EqualFold(filepath.Ext(file), ".zip") {
		return installResult{status: StatusUnverified, message: "私有备份的附件类型需要手动确认"}
	}
	return j.installArchive("private_vault", file)
}

var windowPackageID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]*$`)

func (j installJob) installWinget() installResult {
	id := strings.TrimSpace(j.app.Source.WingetID)
	args, err := wingetInstallArgs(id, j.version, j.wingetUpgrade)
	if err != nil {
		return failedInstallation(err)
	}
	j.progress("winget", StatusInstalling, 45, "请在 WinGet 窗口中查看许可并完成安装")
	if result := j.checkAuthorization(); result.status != "" {
		return result
	}
	if err := runWinGetConsole(j.ctx, args); err != nil {
		return failedInstallation(fmt.Errorf("WinGet 未完成安装：%w", err))
	}
	return completedInstallation("WinGet 安装程序已结束")
}

func wingetInstallArgs(id, version string, upgrade bool) ([]string, error) {
	if !wingetPackageID.MatchString(id) || !windowPackageID.MatchString(version) {
		return nil, errors.New("WinGet 软件包标识或所选版本无效")
	}
	command := "install"
	if upgrade {
		command = "upgrade"
	}
	return []string{command, "--id", id, "--exact", "--version", version, "--source", "winget", "--interactive"}, nil
}

func runWinGetConsole(ctx context.Context, args []string) error {
	exe, err := exec.LookPath("winget.exe")
	if err != nil {
		return err
	}
	path, err := windows.UTF16PtrFromString(exe)
	if err != nil {
		return err
	}
	commandLine, err := windows.UTF16PtrFromString(windows.ComposeCommandLine(append([]string{exe}, args...)))
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// A new console supplies WinGet with interactive input and output.
	// Wait for WinGet and its installer to finish before releasing the batch.
	var process windows.ProcessInformation
	startup := windows.StartupInfo{Cb: uint32(unsafe.Sizeof(windows.StartupInfo{}))}
	if err := windows.CreateProcess(path, commandLine, nil, nil, false, windows.CREATE_NEW_CONSOLE, nil, nil, &startup, &process); err != nil {
		return err
	}
	defer windows.CloseHandle(process.Process)
	windows.CloseHandle(process.Thread)
	if _, err := windows.WaitForSingleObject(process.Process, windows.INFINITE); err != nil {
		return err
	}
	var code uint32
	if err := windows.GetExitCodeProcess(process.Process, &code); err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("退出码 0x%08X", code)
	}
	return nil
}

func (j installJob) installArchive(channel, file string) installResult {
	if j.root == "" && j.targetDir == "" {
		return failedInstallation(errors.New("未配置便携软件目录"))
	}
	dest := j.targetDir
	if dest == "" {
		dest = PortableInstallDirectory(j.root, j.app.DisplayName)
	}
	if !filepath.IsAbs(dest) || filepath.Dir(dest) == dest {
		return failedInstallation(errors.New("无效的便携软件目标目录"))
	}
	if j.targetDir != "" {
		if current, err := os.Lstat(dest); err != nil || !current.IsDir() || current.Mode()&os.ModeSymlink != 0 {
			return failedInstallation(fmt.Errorf("原安装目录已变更，请重扫后重试：%s", dest))
		}
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return failedInstallation(err)
	}
	stage, err := os.MkdirTemp(filepath.Dir(dest), ".appsync-stage-")
	if err != nil {
		return failedInstallation(err)
	}
	defer os.RemoveAll(stage)
	unpacked := filepath.Join(stage, "unpacked")
	if err := os.Mkdir(unpacked, 0o755); err != nil {
		return failedInstallation(err)
	}
	j.progress(channel, StatusInstalling, 86, "正在暂存并检查 ZIP 中的应用入口")
	if err := unpackArchive(j.ctx, file, unpacked); err != nil {
		return failedInstallation(err)
	}
	payload, entry, err := locatePortablePayload(unpacked, j.app.ExeName, j.app.DisplayName, channel == "github_release")
	if err != nil {
		return failedInstallation(err)
	}
	if j.targetDir != "" {
		if strings.EqualFold(filepath.Ext(j.app.ExeName), ".exe") && !strings.EqualFold(j.app.ExeName, entry) {
			return failedInstallation(errors.New("新包中的程序入口与原快捷方式不一致"))
		}
		old, err := os.Lstat(filepath.Join(dest, entry))
		if err != nil || !old.Mode().IsRegular() {
			return failedInstallation(errors.New("无法确认旧版的实际程序入口，已停止原位升级"))
		}
		if err := retainPortableData(j.ctx, dest, payload); err != nil {
			return failedInstallation(fmt.Errorf("暂存旧版数据失败: %w", err))
		}
	}
	if err := writePortableMarker(payload, entry); err != nil {
		return failedInstallation(fmt.Errorf("无法记录便携软件的程序入口：%w", err))
	}
	if result := j.checkAuthorization(); result.status != "" {
		return result
	}
	if err := commitInstallDirectory(j.ctx, payload, dest, j.targetDir != ""); err != nil {
		return failedInstallation(err)
	}
	j.change(func(task *InstallTask) { task.TargetPath = filepath.Join(dest, entry) })
	return completedInstallation("便携软件文件已部署")
}

func writePortableMarker(dir, entry string) error {
	data, err := json.Marshal(struct {
		Entry string `json:"entry"`
	}{Entry: entry})
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, ".appsync-portable.json"), append(data, '\n'), 0o644)
}

func (j installJob) runInstaller(channel, setup string) installResult {
	if j.targetDir != "" {
		return installResult{status: StatusUnverified, message: "所选版本是标准安装包，无法替换当前便携软件的原入口"}
	}
	if strings.EqualFold(filepath.Ext(setup), ".exe") {
		if err := verifyWindowsExecutable(setup); err != nil {
			return failedInstallation(fmt.Errorf("安装程序校验失败：%w", err))
		}
	}
	if result := j.checkAuthorization(); result.status != "" {
		return result
	}
	j.progress(channel, StatusInstalling, 90, "附件 SHA-256 已核验，正在运行安装程序")
	if err := launchInstallerAndWait(j.ctx, setup); err != nil {
		return failedInstallation(err)
	}
	return completedInstallation("安装程序已结束")
}

var installerName = regexp.MustCompile(`(^|[._ -])(?i:setup|installer|install)([._ -]|$)|[a-z0-9](Setup|Installer)([._ -]|$)`)

func locatePortablePayload(unpacked, exeName, displayName string, requireKnownEntry bool) (string, string, error) {
	dir := unpacked
	for {
		items, err := os.ReadDir(dir)
		if err != nil {
			return "", "", err
		}
		var folders, exes []string
		for _, item := range items {
			name := item.Name()
			if item.IsDir() && name != "__MACOSX" {
				folders = append(folders, name)
			} else if strings.EqualFold(filepath.Ext(name), ".exe") && !installerName.MatchString(strings.TrimSuffix(name, filepath.Ext(name))) {
				exes = append(exes, name)
			}
		}
		for _, name := range exes {
			if strings.EqualFold(name, exeName) || strings.EqualFold(name, safeFileName(displayName)+".exe") {
				return dir, name, verifyWindowsExecutable(filepath.Join(dir, name))
			}
		}
		if len(exes) == 1 && !requireKnownEntry {
			return dir, exes[0], verifyWindowsExecutable(filepath.Join(dir, exes[0]))
		}
		if len(exes) != 0 || len(folders) != 1 {
			return "", "", errors.New("ZIP 内未找到唯一可用的 Windows 程序入口")
		}
		dir = filepath.Join(dir, folders[0])
	}
}

func verifyWindowsExecutable(file string) error {
	executable, err := pe.Open(file)
	if err != nil {
		return fmt.Errorf("无法读取 Windows 可执行文件：%w", err)
	}
	defer executable.Close()
	machine := executable.FileHeader.Machine
	supported := machine == pe.IMAGE_FILE_MACHINE_I386
	if runtime.GOARCH == "amd64" || runtime.GOARCH == "arm64" {
		supported = supported || machine == pe.IMAGE_FILE_MACHINE_AMD64
	}
	if runtime.GOARCH == "arm64" {
		supported = supported || machine == pe.IMAGE_FILE_MACHINE_ARM64
	}
	if !supported || executable.FileHeader.Characteristics&pe.IMAGE_FILE_DLL != 0 {
		return errors.New("可执行文件与当前 Windows 架构不兼容")
	}
	return nil
}

func launchInstallerAndWait(ctx context.Context, setup string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	const script = `
$ErrorActionPreference = 'Stop'
$file = $env:APPSYNC_INST_FILE
if ([IO.Path]::GetExtension($file) -ieq '.msi') {
  $p = Start-Process -FilePath (Join-Path $env:WINDIR 'System32\msiexec.exe') -ArgumentList ('/i "' + $file + '" /qf') -WindowStyle Normal -Wait -PassThru
} else {
  $p = Start-Process -FilePath $file -WindowStyle Normal -Wait -PassThru
}
if ($null -eq $p) { exit 1 }
if ($p.ExitCode -in 1641, 3010) { exit 0 }
exit $p.ExitCode
`
	cmd := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cmd.Env = append(os.Environ(), "APPSYNC_INST_FILE="+setup)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("安装程序没有完成：%w（%s）", err, outputExcerpt(out))
	}
	return nil
}

func openURLInBrowser(ctx context.Context, url string) error {
	cmd := exec.CommandContext(ctx, "rundll32", "url.dll,FileProtocolHandler", url)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return cmd.Run()
}

type ghRelease struct {
	TagName string
	Assets  []struct {
		Name               string `json:"name"`
		BrowserDownloadURL string `json:"browser_download_url"`
		Size               int64  `json:"size"`
	}
}

func PickBestWindowsAsset(release ghRelease) (string, string) {
	assets := make([]netutil.GitHubAsset, 0, len(release.Assets))
	for _, asset := range release.Assets {
		assets = append(assets, netutil.GitHubAsset{Name: asset.Name, BrowserDownloadURL: asset.BrowserDownloadURL, Size: asset.Size})
	}
	best := bestWindowsAsset(assets, runtime.GOARCH, false)
	return best.Name, best.BrowserDownloadURL
}

func bestWindowsAsset(assets []netutil.GitHubAsset, arch string, portable bool) netutil.GitHubAsset {
	var best netutil.GitHubAsset
	bestScore := -1
	for _, asset := range assets {
		name := strings.ToLower(asset.Name)
		ext := filepath.Ext(name)
		if (ext != ".exe" && ext != ".msi" && ext != ".zip") || nonWindowsPackageName.MatchString(name) {
			continue
		}
		installer := installerName.MatchString(strings.TrimSuffix(asset.Name, filepath.Ext(asset.Name)))
		if (portable && ext != ".zip") || (ext == ".zip" && installer) ||
			(ext == ".exe" && (!installer || hasPlatformToken(name, "portable"))) {
			continue
		}
		score := windowsArchitectureScore(name, arch)
		if score < 0 {
			continue
		}
		if windowsPlatformName.MatchString(name) {
			score += 25
		}
		if ext != ".zip" {
			score += 75
		}
		if ext == ".exe" {
			score += 10
		}
		if score > bestScore {
			bestScore, best = score, asset
		}
	}
	return best
}

var (
	nonWindowsPackageName = regexp.MustCompile(`(^|[._ -])(darwin|mac(?:os)?|osx|linux|android|freebsd|appimage|symbols|checksums|debug|sourcecode|uninstall(?:er)?|updater)([._ -]|$)`)
	windowsPlatformName   = regexp.MustCompile(`(^|[._ -])(windows|win(?:32|64)?)([._ -]|$)`)
	windowsArm64Name      = regexp.MustCompile(`(^|[._ -])(arm64|aarch64)([._ -]|$)`)
	windowsX64Name        = regexp.MustCompile(`(^|[._ -])(x64|amd64|x86_64|win64|64bit)([._ -]|$)`)
	windowsX86Name        = regexp.MustCompile(`(^|[._ -])(x86|i[3-6]86|ia32|win32|32bit)([._ -]|$)`)
	windowsArm32Name      = regexp.MustCompile(`(^|[._ -])(arm|arm32|armhf|armv7l?)([._ -]|$)`)
	obsidianReleaseTag    = regexp.MustCompile(`^v?([0-9]+\.[0-9]+\.[0-9]+)$`)
)

func windowsArchitectureScore(name, arch string) int {
	switch {
	case windowsArm64Name.MatchString(name):
		if arch == "arm64" {
			return 40
		}
	case windowsX64Name.MatchString(name):
		if arch == "amd64" {
			return 40
		}
		if arch == "arm64" {
			return 20
		}
	case windowsX86Name.MatchString(name):
		if arch == "386" {
			return 40
		}
		if arch == "amd64" || arch == "arm64" {
			return 10
		}
	case !windowsArm32Name.MatchString(name):
		return 0
	}
	return -1
}

func platformReleaseAsset(repo, tag string, assets []netutil.GitHubAsset, arch string, portableOnly bool) netutil.GitHubAsset {
	// Obsidian's Windows download page labels this asset Universal. WinGet's
	// Obsidian.Obsidian manifests list this same NSIS package for x86, x64 and ARM64.
	if !portableOnly && strings.EqualFold(repo, "obsidianmd/obsidian-releases") && (arch == "386" || arch == "amd64" || arch == "arm64") {
		if version := obsidianReleaseTag.FindStringSubmatch(tag); len(version) == 2 {
			want := "Obsidian-" + version[1] + ".exe"
			for _, asset := range assets {
				if asset.Name == want {
					return asset
				}
			}
		}
	}
	return bestWindowsAsset(assets, arch, portableOnly)
}
