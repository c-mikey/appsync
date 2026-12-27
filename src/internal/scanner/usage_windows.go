//go:build windows

package scanner

import (
	"bytes"
	"context"
	"encoding/json"
	"maps"
	"os/exec"
	"syscall"
	"time"
)

type shortcutItem struct {
	ShortcutName string `json:"ShortcutName"`
	TargetPath   string `json:"TargetPath"`
	IconLocation string `json:"IconLocation"`
	PythonIdle   bool   `json:"PythonIdle"`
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
	volumes := make(shortcutVolumes)
	defer volumes.close()
	return scanShortcutFallback(ctx, volumes, volumes.files(ctx, desktopShortcutDirectories()))
}

func scanShortcutFallback(ctx context.Context, volumes shortcutVolumes, paths []string) []shortcutItem {
	if len(paths) == 0 {
		return nil
	}
	// WScript.Shell converts link metadata through the active ANSI code page.
	// Shell.Application exposes the Unicode path, arguments and icon separately.
	const ps = `
$reader = [IO.StreamReader]::new([Console]::OpenStandardInput(), [Text.Encoding]::UTF8)
[Console]::OutputEncoding = [Text.UTF8Encoding]::new($false)
$paths = $reader.ReadToEnd() | ConvertFrom-Json
$shell = New-Object -ComObject Shell.Application
$ws = New-Object -ComObject WScript.Shell
$out = @(foreach ($path in $paths) {
  try {
    $folder = $shell.NameSpace([IO.Path]::GetDirectoryName($path))
    $item = $folder.ParseName([IO.Path]::GetFileName($path))
    if ($item.IsLink -and $item.Path -eq $path) {
      $sc = $item.GetLink
      $icon = ''
      if (!$sc.Arguments) {
        $file = ''
        $index = $sc.GetIconLocation([ref]$file)
        if ($file) { $icon = $file + ',' + $index }
      }
      [PSCustomObject]@{ Path = $path; TargetPath = $sc.Path; Arguments = $sc.Arguments; IconLocation = $icon }
    }
  } catch {}
  # Some virtual Start Menu folders do not expose their links through ParseName.
  try {
    $link = $ws.CreateShortcut($path)
    [PSCustomObject]@{ Path = $path; TargetPath = $link.TargetPath; Arguments = $link.Arguments; IconLocation = $link.IconLocation }
  } catch {}
})
ConvertTo-Json -InputObject $out -Compress
`
	input, err := json.Marshal(paths)
	if err != nil {
		return nil
	}
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := hiddenPSCmd(cctx, ps)
	cmd.Stdin = bytes.NewReader(input)
	out, err := cmd.Output()
	if err != nil {
		return nil
	}
	var results []struct {
		Path string
		shortcutProperties
	}
	if json.Unmarshal(out, &results) != nil {
		return nil
	}
	items := make([]shortcutItem, 0, len(results))
	var accepted string
	for _, result := range results {
		if result.Path == accepted {
			continue
		}
		if item, ok := volumes.item(result.Path, result.shortcutProperties); ok {
			items = append(items, item)
			accepted = result.Path
		}
	}
	return items
}

// batchOfflinePEAndCertInfo reads version resources and embedded signer names
// offline. Authenticode trust is verified independently by the caller.
func batchOfflinePEAndCertInfo(ctx context.Context, exePaths []string) map[string]peMeta {
	result, fallback := nativePEBatch(ctx, exePaths)
	maps.Copy(result, readPowerShellPEMetadata(ctx, fallback))
	return result
}

func nativePEBatch(ctx context.Context, exePaths []string) (map[string]peMeta, []string) {
	seen := make(map[string]bool, len(exePaths))
	result := make(map[string]peMeta, len(exePaths))
	var fallback []string
	for _, p := range exePaths {
		if ctx.Err() != nil {
			break
		}
		if p == "" {
			continue
		}
		key := windowsPathKey(p)
		if seen[key] {
			continue
		}
		seen[key] = true
		if meta, ok := readNativePEMetadata(p); ok {
			result[key] = meta
		} else {
			fallback = append(fallback, p)
		}
	}
	return result, fallback
}

func readPowerShellPEMetadata(ctx context.Context, paths []string) map[string]peMeta {
	if len(paths) == 0 || ctx.Err() != nil {
		return nil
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
	inBytes, _ := json.Marshal(paths)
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
