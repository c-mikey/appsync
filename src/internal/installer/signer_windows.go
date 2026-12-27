package installer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/appsync-project/appsync/internal/scanner"
	"golang.org/x/sys/windows"
)

// Rehash the actual file under a read-only sharing mode. Keep this handle
// open through signature verification and launch so it cannot be replaced.
func lockVerifiedPackage(ctx context.Context, path, digest string) (*os.File, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	handle, err := windows.CreateFile(p, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, errors.New("安装包被占用或不可读，已停止")
	}
	f := os.NewFile(uintptr(handle), path)
	h := sha256.New()
	_, err = io.Copy(h, contextReader{ctx: ctx, reader: io.LimitReader(f, maxDownloadSize+1)})
	if ctx.Err() != nil {
		f.Close()
		return nil, ctx.Err()
	}
	if err != nil || checkPackageDigest(digest, hex.EncodeToString(h.Sum(nil))) != nil {
		f.Close()
		return nil, errors.New("安装包已被修改或读取失败，已停止")
	}
	return f, nil
}

// Only names approved here are eligible. Certificate renewal may preserve
// the same legal entity, but unknown names always require a review.
var catalogSigners = map[string][]string{
	"Tencent.WorkBuddy":          {"Tencent Technology (Shenzhen) Company Limited"},
	"Tencent.ima-copilot":        {"Tencent Technology (Shenzhen) Company Limited"},
	"ByteDance.JianyingPro":      {"深圳市脸萌科技有限公司"},
	"Python.Python.3.15":         {"Python Software Foundation"},
	"Google.Antigravity":         {"Google LLC"},
	"Tailscale.Tailscale":        {"Tailscale Inc."},
	"Alibaba.Quark":              {"ALIBABA (CHINA) NETWORK TECHNOLOGY CO.,LTD."},
	"RARLab.WinRAR":              {"win.rar GmbH"},
	"Logitech.LogiBolt":          {"Logitech Inc"},
	"Logitech.Options":           {"Logitech Inc"},
	"Figma.Figma":                {"Figma, Inc."},
	"ByteDance.Feishu":           {"Beijing Feishu Technology Co.,Ltd.", "Beijing Feishu Technology Co., Ltd.", "北京飞书科技有限公司"},
	"ByteDance.Douyin":           {"Douyin Vision Co., Ltd.", "Beijing Microlive Vision Technology Co., Ltd.", "北京微播视界科技有限公司"},
	"Microsoft.OneDrive":         {"Microsoft Corporation"},
	"Microsoft.VisualStudioCode": {"Microsoft Corporation"},
	"Tencent.TencentMeeting":     {"Tencent Technology (Shenzhen) Company Limited", "腾讯科技(深圳)有限公司"},
	"Tencent.TIM":                {"Tencent Technology (Shenzhen) Company Limited", "腾讯科技(深圳)有限公司"},
	"Tencent.DeskGo":             {"Tencent Technology (Shenzhen) Company Limited"},
	"Tencent.QQ.NT":              {"Tencent Technology (Shenzhen) Company Limited", "腾讯科技(深圳)有限公司"},
	"NetEase.CloudMusic":         {"NetEase (Hangzhou) Network Co., Ltd", "Hangzhou NetEase Cloud Music Technology Co., Ltd.", "杭州网易云音乐科技有限公司"},
	"Baidu.BaiduNetdisk":         {"Beijing Baidu Netcom Science Technology Co., Ltd.", "北京百度网讯科技有限公司"},
}

func verifyT3DesktopInstaller(ctx context.Context, file, tag string) (string, error) {
	signer, err := verifiedSigner(ctx, file)
	if err != nil {
		return "", err
	}
	if signer != "T3 Tools Inc" || !desktopReleaseTag.MatchString(tag) ||
		!scanner.WindowsProductMatches(file, "T3 Code (Beta)", "T3 Tools", strings.TrimPrefix(tag, "v")) {
		return "", errors.New("安装包与 T3 Code 桌面版的签名、产品系列或所选版本不符，已停止")
	}
	return signer, nil
}

func catalogSignerMatches(id, signer string) bool {
	for _, name := range catalogSigners[id] {
		if strings.EqualFold(name, signer) {
			return true
		}
	}
	return false
}

type signedWindowsFile struct {
	Signer, Company, Product, ProductVersion, FileVersion, Original string
}

func verifiedSigner(ctx context.Context, file string) (string, error) {
	info, err := verifiedWindowsFile(ctx, file)
	return info.Signer, err
}

// Authenticode reads the whole file. Large desktop installers can take
// tens of seconds even on a local SSD. Bound the wait without skipping the
// second verification or interpreting slow verification as a bad signature.
func signatureTimeout(bytes int64) time.Duration {
	return 20*time.Second + time.Duration(min(max(bytes, 0), maxDownloadSize)/(8<<20))*time.Second
}

// Get the signing certificate from the signature that Windows validated.
// Never infer the signer from the filename, PE metadata or the peer.
func verifiedWindowsFile(ctx context.Context, file string) (signedWindowsFile, error) {
	if err := ctx.Err(); err != nil {
		return signedWindowsFile{}, err
	}
	stat, err := os.Stat(file)
	if err != nil || !stat.Mode().IsRegular() || stat.Size() == 0 || !scanner.TrustedWindowsFile(file) {
		return signedWindowsFile{}, errors.New("Windows 未能验证安装包的数字签名，已停止")
	}
	sys, err := windows.GetSystemDirectory()
	if err != nil {
		return signedWindowsFile{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, signatureTimeout(stat.Size()))
	defer cancel()
	const script = `
$ErrorActionPreference = 'Stop'
[Console]::OutputEncoding = [Text.Encoding]::UTF8
$sig = Get-AuthenticodeSignature -LiteralPath $env:APPSYNC_VERIFY_FILE
if ($sig.Status -ne 'Valid' -or $sig.SignatureType -ne 'Authenticode') { exit 1 }
$v = [Diagnostics.FileVersionInfo]::GetVersionInfo($env:APPSYNC_VERIFY_FILE)
@{
    Signer = $sig.SignerCertificate.GetNameInfo([System.Security.Cryptography.X509Certificates.X509NameType]::SimpleName,$false)
    Product = $v.ProductName
    Company = $v.CompanyName
    Original = $v.OriginalFilename
    FileVersion = $v.FileVersion
    ProductVersion = $v.ProductVersion
} | ConvertTo-Json -Compress`
	cmd := exec.CommandContext(ctx, filepath.Join(sys, "WindowsPowerShell", "v1.0", "powershell.exe"), "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", script)
	cmd.Dir = sys
	cmd.Env = append(os.Environ(), "APPSYNC_VERIFY_FILE="+file, "PSModulePath="+filepath.Join(sys, "WindowsPowerShell", "v1.0", "Modules"))
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := cmd.Output()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return signedWindowsFile{}, errors.New("验证 Windows 数字签名超时，未运行安装包，请重试")
	}
	if ctx.Err() != nil {
		return signedWindowsFile{}, ctx.Err()
	}
	var info signedWindowsFile
	if err != nil || json.Unmarshal([]byte(strings.TrimPrefix(string(out), "\uFEFF")), &info) != nil || info.Signer == "" {
		return signedWindowsFile{}, errors.New("无法核实安装包的签名厂商，已停止")
	}
	return info, nil
}
