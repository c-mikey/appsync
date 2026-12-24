//go:build windows

package watcher

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/scanner"
	"golang.org/x/sys/windows/registry"
)

const contextMenuKeyPath = `Software\Classes\exefile\shell\AppSyncEnroll`

// ManualEnrollRecord 持久化保存在 .localdata/manual-apps.json 的手动收录绿色软件
type ManualEnrollRecord struct {
	Entry model.AppEntry       `json:"entry"`
	Meta  scanner.LocalAppMeta `json:"meta"`
}

// InspectExeResult 手动选中或右键收录某 .exe 时自动提取出的身世预览（绝不让用户手贴网址）
type InspectExeResult struct {
	RawExePath    string          `json:"rawExePath"`
	DisplayPath   string          `json:"displayPath"`
	SuggestedName string          `json:"suggestedName"`
	Version       string          `json:"version"`
	Publisher     string          `json:"publisher"`
	Signer        string          `json:"signer"`
	ExactSignals  []string        `json:"exactSignals"`
	Source        model.SourceInfo `json:"source"`
	AlreadyKnown  bool            `json:"alreadyKnown"`
}

// PickExeDialog 调用 Windows 原生文件选择框让用户点选要收录的绿色软件 .exe
func PickExeDialog(ctx context.Context) (string, error) {
	const ps = `
Add-Type -AssemblyName System.Windows.Forms
$dlg = New-Object System.Windows.Forms.OpenFileDialog
$dlg.Title = "选择要收录到 AppSync 清单的绿色软件主程序 (.exe)"
$dlg.Filter = "可执行程序 (*.exe)|*.exe"
$dlg.CheckFileExists = $true
if ($dlg.ShowDialog() -eq [System.Windows.Forms.DialogResult]::OK) {
  [Console]::OutputEncoding = [System.Text.Encoding]::UTF8
  Write-Output $dlg.FileName
}
`
	cctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(cctx, "powershell", "-NoProfile", "-STA", "-Command", ps)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// InspectExeForEnroll 自动提取任意 .exe 的 PE / Go / Electron / 离线签名 / Zone.Identifier 身世信息
func InspectExeForEnroll(ctx context.Context, exePath string) (*InspectExeResult, error) {
	exePath = strings.TrimSpace(strings.Trim(exePath, `"`))
	if exePath == "" {
		return nil, errors.New("未选择可执行文件")
	}
	st, err := os.Stat(exePath)
	if err != nil || st.IsDir() {
		return nil, fmt.Errorf("文件不存在或不是有效的 .exe: %s", exePath)
	}

	pe := readSinglePEMeta(ctx, exePath)
	electron := scanner.DetectElectronPedigree(exePath)
	goMod := scanner.DetectGoBuildInfo(exePath)
	zoneURL := scanner.ReadZoneIdentifierURL(exePath)

	signals := []string{}
	src := model.SourceInfo{Kind: "unknown"}

	if gh := electron.GitHubRepo(); gh != "" {
		signals = append(signals, "electron_github:"+gh)
		src.Kind = "github_release"
		src.GitHubRepo = gh
		src.Confidence = 0.98
		src.ResolvedBy = "electron_meta"
	}
	if goMod != "" && strings.Contains(goMod, "/") {
		signals = append(signals, "go_buildinfo:"+goMod)
		if src.Kind == "unknown" {
			if strings.Contains(strings.ToLower(goMod), "github.com/") {
				parts := strings.Split(goMod, "/")
				if len(parts) >= 3 {
					src.Kind = "github_release"
					src.GitHubRepo = parts[1] + "/" + parts[2]
					src.Confidence = 0.96
					src.ResolvedBy = "go_buildinfo"
				}
			} else {
				src.Kind = "official_web"
				src.HomepageURL = "https://" + goMod
				src.Confidence = 0.90
				src.ResolvedBy = "go_buildinfo"
			}
		}
	}
	if zoneURL != "" {
		signals = append(signals, "zone_identifier")
		src.DownloadPageURL = zoneURL
		if src.Kind == "unknown" {
			src.Kind = "official_web"
			src.Confidence = 0.82
			src.ResolvedBy = "zone_id"
		}
	}

	suggestedName := strings.TrimSpace(pe.ProductName)
	if suggestedName == "" {
		suggestedName = strings.TrimSuffix(filepath.Base(exePath), filepath.Ext(exePath))
	}

	return &InspectExeResult{
		RawExePath:    exePath,
		DisplayPath:   scanner.SanitizePath(exePath),
		SuggestedName: suggestedName,
		Version:       strings.TrimSpace(pe.ProductVersion),
		Publisher:     strings.TrimSpace(pe.CompanyName),
		Signer:        pe.Signer,
		ExactSignals:  signals,
		Source:        src,
	}, nil
}

// BuildManualRecord 构造手动收录的标准 AppEntry 与本地卸载元数据
func BuildManualRecord(insp *InspectExeResult, customName string) ManualEnrollRecord {
	name := strings.TrimSpace(customName)
	if name == "" {
		name = insp.SuggestedName
	}
	now := model.NowRFC3339()
	tier := model.Tier2Clues
	srcStatus := model.SourceNeedsAI
	if len(insp.ExactSignals) > 0 {
		tier = model.Tier1Exact
		srcStatus = model.SourceIdentified
	} else if insp.Publisher == "" && insp.Signer == "" {
		tier = model.Tier3Unknown
		srcStatus = model.SourceUnresolved
	}

	appID := "portable." + normSimple(name)
	if insp.Source.GitHubRepo != "" {
		appID = "gh." + strings.ToLower(strings.ReplaceAll(insp.Source.GitHubRepo, "/", "."))
	}

	dir := filepath.Dir(insp.RawExePath)
	entry := model.AppEntry{
		AppID:           appID,
		DisplayName:     name,
		Version:         insp.Version,
		Publisher:       insp.Publisher,
		PEProductName:   insp.SuggestedName,
		SignerSubject:   insp.Signer,
		InstallKind:     model.InstallKindPortable,
		DiscoverySource: "manual_enrolled",
		ActuallyUsed:    true,
		InstallPath:     scanner.SanitizePath(dir),
		ExeName:         filepath.Base(insp.RawExePath),
		PedigreeTier:    tier,
		SourceStatus:    srcStatus,
		ExactSignals:    insp.ExactSignals,
		Source:          insp.Source,
		UserState:       model.StateTracked,
		LastSeenAt:      now,
	}
	meta := scanner.LocalAppMeta{
		AppID:         appID,
		DisplayName:   name,
		Publisher:     insp.Publisher,
		InstallKind:   model.InstallKindPortable,
		RawInstallDir: dir,
		RawExePath:    insp.RawExePath,
	}
	return ManualEnrollRecord{Entry: entry, Meta: meta}
}

// LoadManualRecords 读取本地持久化的手动收录列表
func LoadManualRecords(dataDir string) []ManualEnrollRecord {
	p := filepath.Join(dataDir, "manual-apps.json")
	raw, err := os.ReadFile(p)
	if err != nil {
		return nil
	}
	var list []ManualEnrollRecord
	_ = json.Unmarshal(raw, &list)
	return list
}

// SaveManualRecord 新增或覆盖保存一条手动收录记录
func SaveManualRecord(dataDir string, rec ManualEnrollRecord) error {
	list := LoadManualRecords(dataDir)
	updated := false
	for i := range list {
		if list[i].Entry.AppID == rec.Entry.AppID {
			list[i] = rec
			updated = true
			break
		}
	}
	if !updated {
		list = append(list, rec)
	}
	_ = os.MkdirAll(dataDir, 0o755)
	data, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dataDir, "manual-apps.json"), data, 0o644)
}

// --- Windows 资源管理器右键菜单「收录到 AppSync 清单」（纯 HKCU，免管理员权限！） ---

func IsContextMenuInstalled() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, contextMenuKeyPath, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	k.Close()
	return true
}

func InstallContextMenu(exePath string) error {
	if exePath == "" {
		var err error
		exePath, err = os.Executable()
		if err != nil {
			return err
		}
	}
	k, _, err := registry.CreateKey(registry.CURRENT_USER, contextMenuKeyPath, registry.SET_VALUE)
	if err != nil {
		return err
	}
	_ = k.SetStringValue("", "收录到 AppSync 软件清单")
	_ = k.SetStringValue("Icon", exePath)
	k.Close()

	ck, _, err := registry.CreateKey(registry.CURRENT_USER, contextMenuKeyPath+`\command`, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer ck.Close()
	return ck.SetStringValue("", fmt.Sprintf(`"%s" --enroll "%%1"`, exePath))
}

func UninstallContextMenu() error {
	_ = registry.DeleteKey(registry.CURRENT_USER, contextMenuKeyPath+`\command`)
	err := registry.DeleteKey(registry.CURRENT_USER, contextMenuKeyPath)
	if err != nil && !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	return nil
}

type singlePEMeta struct {
	ProductName    string `json:"ProductName"`
	CompanyName    string `json:"CompanyName"`
	ProductVersion string `json:"ProductVersion"`
	Signer         string `json:"Signer"`
}

func readSinglePEMeta(ctx context.Context, exePath string) singlePEMeta {
	const ps = `
[Console]::OutputEncoding = [System.Text.Encoding]::UTF8
$p = $env:APPSYNC_INSPECT_EXE
try {
  $vi = (Get-Item -LiteralPath $p -ErrorAction Stop).VersionInfo
  $signer = ""
  try {
    $c = [System.Security.Cryptography.X509Certificates.X509Certificate]::CreateFromSignedFile($p)
    if ($c) { $signer = $c.Subject }
  } catch {}
  [PSCustomObject]@{
    ProductName    = [string]$vi.ProductName
    CompanyName    = [string]$vi.CompanyName
    ProductVersion = [string]$vi.ProductVersion
    Signer         = $signer
  } | ConvertTo-Json -Compress
} catch {}
`
	cctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, "powershell", "-NoProfile", "-NonInteractive", "-Command", ps)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cmd.Env = append(os.Environ(), "APPSYNC_INSPECT_EXE="+exePath)
	out, err := cmd.Output()
	if err != nil {
		return singlePEMeta{}
	}
	var m singlePEMeta
	_ = json.Unmarshal(out, &m)
	return m
}
