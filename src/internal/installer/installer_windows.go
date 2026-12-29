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
	"github.com/appsync-project/appsync/internal/scanner"
	"golang.org/x/sys/windows"
)

func (j installJob) execute(p *peer.PairedPeerInfo) installResult {
	switch j.channel {
	case "winget_manifest":
		file, cleanup, err := j.getCatalogPackage()
		if err != nil {
			return installationIssue(err)
		}
		defer cleanup()
		return j.runInstaller(j.channel, file)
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
		// Keep the verified file read-only while rescanning the machine and
		// running the installer or extracting the portable archive.
		locked, err := lockVerifiedPackage(j.ctx, file, j.githubPackage.Digest)
		if err != nil {
			return installationIssue(err)
		}
		defer locked.Close()
		switch j.githubPackage.Kind {
		case GitHubPackagePortable:
			return j.installArchive("github_release", file)
		case GitHubPackageInstaller:
			if strings.EqualFold(j.githubPackage.Repository, "pingdotgg/t3code") {
				j.progress(j.channel, StatusVerifying, 84, "文件摘要已核对，正在验证 T3 Code 的版本和数字签名")
				signer, err := verifyT3DesktopInstaller(j.ctx, file, j.githubPackage.Version)
				if err != nil {
					return installationIssue(err)
				}
				j.change(func(t *InstallTask) { t.Signer = signer })
			}
			return j.runInstaller("github_release", file)
		}
		return failedInstallation(errors.New("所选附件类型不适用于 Windows"))
	case "winget":
		if !j.sourceCanAutoInstall() || j.targetDir != "" {
			return installResult{status: StatusUnverified, message: "无法按当前方案通过 Winget 覆盖原入口"}
		}
		return j.installWinget()
	case "microsoft_store":
		return j.openStoreListing(launchStoreListing)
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
	if err := j.beginApply(); err != nil {
		return failedInstallation(err)
	}
	if err := runWinGetConsole(j.ctx, args); err != nil {
		return setupIssue(fmt.Errorf("WinGet 未完成安装：%w", err))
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
	return winGetExitError(code)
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
	parent := filepath.Dir(dest)
	validateDestination := func() error {
		if j.targetDir == "" {
			return ValidatePortableInstallDirectory(dest)
		}
		return ValidatePortableRoot(parent)
	}
	if err := validateDestination(); err != nil {
		return failedInstallation(err)
	}
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return failedInstallation(err)
	}
	parentInfo, err := os.Lstat(parent)
	if err != nil || !parentInfo.IsDir() || ValidatePortableRoot(parent) != nil {
		return failedInstallation(errors.New("创建安装目录后路径已变更，请重新核对"))
	}
	stage, err := os.MkdirTemp(parent, ".appsync-stage-")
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
	payload, entry, err := locatePortablePayload(unpacked, j.app.ExeName)
	if err != nil {
		return failedInstallation(err)
	}
	entryDigest, err := portableDigest(j.ctx, filepath.Join(payload, entry))
	if err != nil {
		return failedInstallation(fmt.Errorf("无法核对便携程序入口：%w", err))
	}
	if channel == "lan_peer" && j.peerEntryDigest != "" && entryDigest != j.peerEntryDigest {
		return installResult{status: StatusUnverified, message: "配对电脑上的主程序已改变，即使版本相同也需重新核对。未写入安装目录"}
	}
	if err := writePortableMarker(payload, entry); err != nil {
		return failedInstallation(fmt.Errorf("无法记录便携软件的程序入口：%w", err))
	}
	var receiptPath string
	var previousReceipt, nextReceipt *portablePackageReceipt
	if channel == "github_release" && j.githubPackage.Repository != "" {
		receiptPath = portableReceiptPath(j.manager.downloadRoot, dest)
		if receiptPath != "" {
			previousReceipt = readPortableReceipt(receiptPath, j.githubPackage.Repository, j.app.Version)
			nextReceipt = collectPortableReceipt(j.ctx, payload, j.githubPackage.Repository, j.version)
		}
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
	if result := j.checkAuthorization(); result.status != "" {
		return result
	}
	if current, err := os.Lstat(parent); err != nil || !os.SameFile(current, parentInfo) {
		return installResult{status: StatusUnverified, message: "安装目录已改变，请重新选择目标文件夹"}
	}
	if err := validateDestination(); err != nil {
		return installResult{status: StatusUnverified, message: err.Error()}
	}
	if err := j.beginApply(); err != nil {
		return failedInstallation(err)
	}
	backup, err := deployInstallDirectory(j.ctx, payload, dest, j.targetDir != "")
	if err != nil {
		var recovery *installRecoveryError
		if errors.As(err, &recovery) {
			return installResult{status: StatusUnverified, message: recovery.Error()}
		}
		return failedInstallation(err)
	}
	j.change(func(task *InstallTask) {
		task.TargetPath, task.EntrySHA256, task.Unpacked = filepath.Join(dest, entry), entryDigest, true
	})
	result := completedInstallation("便携软件文件已部署")
	result.finishVerification = func(verified bool) string {
		return finishPortableDeployment(j.ctx, verified, backup, dest, entry, receiptPath, previousReceipt, nextReceipt)
	}
	return result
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
	j.progress(channel, StatusInstalling, 90, "安装包已校验，正在等待安装程序结束。随后将核对本机版本")
	var catalog CatalogPackage
	if channel == "winget_manifest" {
		catalog = j.catalogPackage
	}
	if err := j.beginApply(); err != nil {
		return failedInstallation(err)
	}
	if err := launchInstallerAndWait(j.ctx, setup, catalog); err != nil {
		return setupIssue(err)
	}
	return completedInstallation("安装程序已结束")
}

var installerName = regexp.MustCompile(`(^|[._ -])(?i:setup|installer|install)([._ -]|$)|[a-z0-9](Setup|Installer)([._ -]|$)`)

// A display name can also be the name of a helper in the same archive.
// Only the exact confirmed entry is eligible, even for a one-file ZIP.
func locatePortablePayload(unpacked, exeName string) (string, string, error) {
	if !validPackageName(exeName) || !strings.EqualFold(filepath.Ext(exeName), ".exe") ||
		installerName.MatchString(strings.TrimSuffix(exeName, filepath.Ext(exeName))) {
		return "", "", errors.New("清单未提供可核实的便携程序入口，请在来源电脑刷新列表")
	}
	dir := unpacked
	for {
		items, err := os.ReadDir(dir)
		if err != nil {
			return "", "", err
		}
		var folders []string
		var entry string
		hasEXE := false
		for _, item := range items {
			name := item.Name()
			if item.IsDir() {
				if name != "__MACOSX" {
					folders = append(folders, name)
				}
				continue
			}
			if !strings.EqualFold(filepath.Ext(name), ".exe") {
				continue
			}
			hasEXE = true
			if strings.EqualFold(name, exeName) && item.Type().IsRegular() {
				if entry != "" {
					return "", "", errors.New("ZIP 中存在多个同名程序入口")
				}
				entry = name
			}
		}
		if entry != "" {
			return dir, entry, verifyWindowsExecutable(filepath.Join(dir, entry))
		}
		if hasEXE || len(folders) != 1 {
			return "", "", fmt.Errorf("ZIP 中找不到清单指定的程序 %s，已停止部署", exeName)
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
	if !supported {
		return errors.New("可执行文件与当前 Windows 架构不兼容")
	}
	flags := executable.Characteristics
	if flags&pe.IMAGE_FILE_EXECUTABLE_IMAGE == 0 || flags&pe.IMAGE_FILE_DLL != 0 {
		return errors.New("该文件不是可独立运行的 Windows 应用")
	}
	var entry uint32
	var subsystem uint16
	switch header := executable.OptionalHeader.(type) {
	case *pe.OptionalHeader32:
		if machine == pe.IMAGE_FILE_MACHINE_I386 {
			entry, subsystem = header.AddressOfEntryPoint, header.Subsystem
		}
	case *pe.OptionalHeader64:
		if machine != pe.IMAGE_FILE_MACHINE_I386 {
			entry, subsystem = header.AddressOfEntryPoint, header.Subsystem
		}
	}
	if entry == 0 || (subsystem != pe.IMAGE_SUBSYSTEM_WINDOWS_GUI && subsystem != pe.IMAGE_SUBSYSTEM_WINDOWS_CUI) {
		return errors.New("文件缺少有效的 Windows 应用入口")
	}
	for _, section := range executable.Sections {
		if section.Characteristics&pe.IMAGE_SCN_MEM_EXECUTE != 0 && entry >= section.VirtualAddress &&
			entry-section.VirtualAddress < section.Size {
			var b [1]byte
			if _, err := section.ReadAt(b[:], int64(entry-section.VirtualAddress)); err == nil {
				return nil
			}
		}
	}
	return errors.New("Windows 应用的程序入口不可用")
}

var errRestartRequired = errors.New("安装程序要求重启 Windows，重启后请刷新本机软件核对版本")
var errRestartBeforeInstall = errors.New("Windows 需要先重启，重启后请重新选择安装")
var errSetupCancelled = errors.New("已取消安装")

func setupIssue(err error) installResult {
	switch {
	case errors.Is(err, errSetupCancelled):
		return installResult{status: StatusCancelled, message: errSetupCancelled.Error()}
	case errors.Is(err, errRestartRequired), errors.Is(err, errRestartBeforeInstall):
		return installResult{status: StatusUnverified, message: err.Error(), restartRequired: true}
	default:
		return failedInstallation(err)
	}
}

func setupExitError(code uint32) error {
	switch code {
	case 1641, 3010:
		return errRestartRequired
	case 1602, 1223, 0x800704C7: // ERROR_CANCELLED as a Win32 code or HRESULT
		return errSetupCancelled
	}
	return nil
}

// WinGet also translates installer results to its own HRESULTs.
// See microsoft/winget-cli, AppInstallerSharedLib/Public/AppInstallerErrors.h.
func winGetExitError(code uint32) error {
	switch code {
	case 0:
		return nil
	case 0x8A150109, 0x8A15010B:
		return errRestartRequired
	case 0x8A15010A:
		return errRestartBeforeInstall
	case 0x8A15010C, 0x8A150077:
		return errSetupCancelled
	}
	if err := setupExitError(code); err != nil {
		return err
	}
	return fmt.Errorf("退出码 0x%08X", code)
}

func launchInstallerAndWait(ctx context.Context, setup string, catalog CatalogPackage) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	// Feishu starts the desktop client before setup exits. Start-Process
	// -Wait would also wait for that client. Keep waiting for the full tree
	// for other installers, which may hand off installation to a child.
	setupOnly := catalog.ID == "ByteDance.Feishu" && catalog.Scope == "user" && strings.EqualFold(filepath.Ext(setup), ".exe")
	currentUser := catalog.ID == "Alibaba.Quark" && catalog.Scope == "user"
	const script = `
$ErrorActionPreference = 'Stop'
$file = $env:APPSYNC_INST_FILE
try {
  if ($env:APPSYNC_INST_SETUP_ONLY -eq 'true') {
    $p = [Diagnostics.Process]::Start($file)
    if ($null -ne $p) { $p.WaitForExit() }
  } else {
    $options = @{ FilePath = $file; WindowStyle = 'Normal'; Wait = $true; PassThru = $true }
    if ([IO.Path]::GetExtension($file) -ieq '.msi') {
      $options.FilePath = [IO.Path]::Combine([Environment]::SystemDirectory, 'msiexec.exe')
      $options.ArgumentList = '/i "' + $file + '" /qf'
    } elseif ($env:APPSYNC_INST_CURRENT_USER -eq 'true') {
      $options.ArgumentList = '/CURRENTUSER'
    }
    $p = Microsoft.PowerShell.Management\Start-Process @options
  }
} catch {
  for ($exception = $_.Exception; $exception; $exception = $exception.InnerException) {
    if ($exception -is [ComponentModel.Win32Exception] -and $exception.NativeErrorCode -eq 1223) { exit 1223 }
  }
  throw
}
if ($null -eq $p) { exit 1 }
if ($null -eq $p.ExitCode) { exit 1 }
exit $p.ExitCode
`
	sys, err := windows.GetSystemDirectory()
	if err != nil {
		return err
	}
	cmd := exec.Command(filepath.Join(sys, "WindowsPowerShell", "v1.0", "powershell.exe"), "-NoProfile", "-NonInteractive", "-Command", script)
	cmd.Dir = sys
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cmd.Env = append(os.Environ(), "APPSYNC_INST_FILE="+setup, fmt.Sprintf("APPSYNC_INST_CURRENT_USER=%t", currentUser),
		fmt.Sprintf("APPSYNC_INST_SETUP_ONLY=%t", setupOnly),
		"PSModulePath="+filepath.Join(sys, "WindowsPowerShell", "v1.0", "Modules"))
	var out []byte
	if setupOnly {
		// A long-lived client can inherit output pipes and delay Cmd.Wait.
		err = cmd.Run()
	} else {
		out, err = cmd.CombinedOutput()
	}
	if err != nil {
		var exited *exec.ExitError
		if errors.As(err, &exited) {
			if issue := setupExitError(uint32(exited.ExitCode())); issue != nil {
				return issue
			}
			if len(out) == 0 {
				return fmt.Errorf("安装未完成，安装程序返回错误码 %d", exited.ExitCode())
			}
		}
		return fmt.Errorf("安装程序没有完成：%w（%s）", err, outputExcerpt(out))
	}
	return nil
}

// The calling service and the final hand-off each derive the link from
// the package identity. Do not accept an external URI from the webview.
func (j installJob) openStoreListing(launch func(string) error) installResult {
	uri := scanner.StoreListingURI(j.app)
	if uri == "" || j.targetDir != "" {
		return failedInstallation(errors.New("无法核对商店应用标识，请刷新对方清单"))
	}
	if result := j.checkAuthorization(); result.status != "" {
		return result
	}
	if err := launch(uri); err != nil {
		return failedInstallation(errors.New("无法打开 Microsoft Store。请检查商店是否可用，或向发布者获取安装包"))
	}
	return installResult{status: StatusOpenedStore, message: "已请求打开 Microsoft Store。请核对发布者、价格和版本，获取后刷新本机清单。"}
}

func launchStoreListing(uri string) error {
	path, err := windows.UTF16PtrFromString(uri)
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, nil, path, nil, nil, windows.SW_SHOWNORMAL)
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
	desktopReleaseTag     = regexp.MustCompile(`^v?([0-9]+\.[0-9]+\.[0-9]+)$`)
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
	if strings.EqualFold(repo, "pingdotgg/t3code") {
		// Never substitute a portable zip or the t3 command-line tools.
		suffix := map[string]string{"amd64": "x64", "arm64": "arm64"}[arch]
		if !portableOnly && suffix != "" && strings.HasPrefix(tag, "v") && desktopReleaseTag.MatchString(tag) {
			want := "T3-Code-" + tag[1:] + "-" + suffix + ".exe"
			var match netutil.GitHubAsset
			for _, asset := range assets {
				if asset.Name == want {
					if match.Name != "" {
						return netutil.GitHubAsset{}
					}
					match = asset
				}
			}
			return match
		}
		return netutil.GitHubAsset{}
	}
	if strings.EqualFold(repo, "git-for-windows/git") {
		version := GitWindowsVersion(tag)
		suffix := map[string]string{"amd64": "64-bit", "arm64": "arm64", "386": "32-bit"}[arch]
		if !portableOnly && version != "" && suffix != "" {
			for _, asset := range assets {
				if asset.Name == "Git-"+version+"-"+suffix+".exe" {
					return asset
				}
			}
		}
		return netutil.GitHubAsset{}
	}
	// Obsidian's Windows download page labels this asset Universal. WinGet's
	// Obsidian.Obsidian manifests list this same NSIS package for x86, x64 and ARM64.
	if !portableOnly && strings.EqualFold(repo, "obsidianmd/obsidian-releases") && (arch == "386" || arch == "amd64" || arch == "arm64") {
		if version := desktopReleaseTag.FindStringSubmatch(tag); len(version) == 2 {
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
