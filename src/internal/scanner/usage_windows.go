//go:build windows

package scanner

import (
	"bytes"
	"context"
	"encoding/json"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

type shortcutItem struct {
	ShortcutName string `json:"ShortcutName"`
	TargetPath   string `json:"TargetPath"`
	IconLocation string `json:"IconLocation"`
}

type peMeta struct {
	ProductName      string `json:"ProductName"`
	CompanyName      string `json:"CompanyName"`
	FileDescription  string `json:"FileDescription"`
	OriginalFilename string `json:"OriginalFilename"`
	ProductVersion   string `json:"ProductVersion"`
	SigStatus        string `json:"SigStatus"`
	Signer           string `json:"Signer"`
}

func hiddenPSCmd(ctx context.Context, script string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "powershell", "-NoProfile", "-NonInteractive", "-Command", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return cmd
}

func scanShortcuts(ctx context.Context) []shortcutItem {
	const ps = `
[Console]::OutputEncoding = [System.Text.Encoding]::UTF8
$dirs = @(
  "$env:APPDATA\Microsoft\Windows\Start Menu\Programs",
  "$env:ProgramData\Microsoft\Windows\Start Menu\Programs",
  "$env:USERPROFILE\Desktop",
  "$env:PUBLIC\Desktop",
  "$env:APPDATA\Microsoft\Internet Explorer\Quick Launch\User Pinned\TaskBar"
)
$ws = New-Object -ComObject WScript.Shell
$out = @()
foreach ($d in $dirs) {
  if (Test-Path $d) {
    Get-ChildItem -Path $d -Filter *.lnk -Recurse -ErrorAction SilentlyContinue | ForEach-Object {
      try {
        $sc = $ws.CreateShortcut($_.FullName)
        if ($sc.TargetPath -and $sc.TargetPath.ToLowerInvariant().EndsWith('.exe') -and (Test-Path -LiteralPath $sc.TargetPath -PathType Leaf)) {
          $icon = ""
          if (-not $sc.Arguments) { $icon = $sc.IconLocation }
          $out += [PSCustomObject]@{ ShortcutName = $_.BaseName; TargetPath = $sc.TargetPath; IconLocation = $icon }
        }
      } catch {}
    }
  }
}
$out | ConvertTo-Json -Compress
`
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	out, err := hiddenPSCmd(cctx, ps).Output()
	if err != nil {
		return nil
	}
	raw := strings.TrimSpace(string(out))
	if raw == "" {
		return nil
	}
	var list []shortcutItem
	if strings.HasPrefix(raw, "{") {
		var single shortcutItem
		if json.Unmarshal([]byte(raw), &single) == nil {
			return []shortcutItem{single}
		}
		return nil
	}
	_ = json.Unmarshal([]byte(raw), &list)
	return list
}

// batchOfflinePEAndCertInfo 离线批量提取 PE VersionInfo 与 X.509 签名主体（无 CRL 在线阻塞，<1s 完成）
func batchOfflinePEAndCertInfo(ctx context.Context, exePaths []string) map[string]peMeta {
	if len(exePaths) == 0 {
		return map[string]peMeta{}
	}
	seen := make(map[string]bool, len(exePaths))
	uniq := make([]string, 0, len(exePaths))
	for _, p := range exePaths {
		if p == "" {
			continue
		}
		low := windowsPathKey(p)
		if !seen[low] {
			seen[low] = true
			uniq = append(uniq, p)
		}
	}
	if len(uniq) == 0 {
		return map[string]peMeta{}
	}

	const ps = `
[Console]::InputEncoding = [System.Text.Encoding]::UTF8
[Console]::OutputEncoding = [System.Text.Encoding]::UTF8
$paths = [Console]::In.ReadToEnd() | ConvertFrom-Json
$res = @{}
foreach ($p in $paths) {
  try {
    $vi = (Get-Item -LiteralPath $p -ErrorAction Stop).VersionInfo
    $signer = ""
    $sigStatus = "NotSigned"
    try {
      $cert = [System.Security.Cryptography.X509Certificates.X509Certificate]::CreateFromSignedFile($p)
      if ($cert) {
        # Do not split a DN at commas: legal names often contain them.
        $x509 = [System.Security.Cryptography.X509Certificates.X509Certificate2]::new($cert)
        try {
          $signer = $x509.GetNameInfo([System.Security.Cryptography.X509Certificates.X509NameType]::SimpleName, $false)
        } finally { $x509.Dispose(); $cert.Dispose() }
        $sigStatus = "SignedOffline"
      }
    } catch {}
    $res[$p] = [PSCustomObject]@{
      ProductName      = [string]$vi.ProductName
      CompanyName      = [string]$vi.CompanyName
      FileDescription  = [string]$vi.FileDescription
      OriginalFilename = [string]$vi.OriginalFilename
      ProductVersion   = [string]$vi.ProductVersion
      SigStatus        = $sigStatus
      Signer           = $signer
    }
  } catch {}
}
$res | ConvertTo-Json -Depth 3 -Compress
`
	inBytes, _ := json.Marshal(uniq)
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := hiddenPSCmd(cctx, ps)
	cmd.Stdin = bytes.NewReader(inBytes)
	out, err := cmd.Output()
	if err != nil {
		return map[string]peMeta{}
	}
	var byPath map[string]peMeta
	_ = json.Unmarshal(bytes.TrimSpace(out), &byPath)
	res := make(map[string]peMeta, len(byPath))
	for path, pe := range byPath {
		res[windowsPathKey(path)] = pe
	}
	return res
}
