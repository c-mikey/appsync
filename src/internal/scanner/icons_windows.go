//go:build windows

package scanner

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// ExtractAppIconsBatch 批量提取本地 .exe 的高清 Windows 图标（优先 128px/64px），
// 并自动裁切图标自带的透明留白、识别满幅方块图标实现满幅显示，缓存为 96x96 PNG。
func ExtractAppIconsBatch(ctx context.Context, cacheDir string, metaMap map[string]LocalAppMeta) map[string]string {
	result := make(map[string]string, len(metaMap))
	if len(metaMap) == 0 {
		return result
	}
	_ = os.MkdirAll(cacheDir, 0o755)

	type pendingJob struct {
		AppID   string `json:"appId"`
		ExePath string `json:"exePath"`
		OutFile string `json:"outFile"`
	}
	var pending []pendingJob

	for appID, meta := range metaMap {
		exe := strings.TrimSpace(meta.RawExePath)
		if exe == "" {
			continue
		}
		if strings.Contains(strings.ToLower(exe), `\microsoft\windowsapps\`) {
			continue
		}
		sum := sha1.Sum([]byte(strings.ToLower(exe)))
		iconFile := filepath.Join(cacheDir, "v2_"+hex.EncodeToString(sum[:8])+".png")
		if raw, err := os.ReadFile(iconFile); err == nil && len(raw) > 50 {
			result[appID] = "data:image/png;base64," + base64.StdEncoding.EncodeToString(raw)
			continue
		}
		if st, err := os.Stat(exe); err == nil && !st.IsDir() && st.Size() > 0 {
			pending = append(pending, pendingJob{
				AppID:   appID,
				ExePath: exe,
				OutFile: iconFile,
			})
		}
	}

	if len(pending) > 0 {
		const ps = `
Add-Type -AssemblyName System.Drawing
$code = @"
using System;
using System.Drawing;
using System.Runtime.InteropServices;

public static class HiResIconExtractor {
    [DllImport("user32.dll", CharSet = CharSet.Unicode)]
    private static extern uint PrivateExtractIcons(
        string szFileName, int nIconIndex, int cxIcon, int cyIcon,
        IntPtr[] phicon, uint[] piconid, uint nIcons, uint flags);

    [DllImport("user32.dll", SetLastError = true)]
    private static extern bool DestroyIcon(IntPtr hIcon);

    public static Bitmap ExtractBest(string path) {
        int[] sizes = new int[] { 128, 64, 48 };
        foreach (int sz in sizes) {
            IntPtr[] hIcons = new IntPtr[1];
            uint[] ids = new uint[1];
            uint count = PrivateExtractIcons(path, 0, sz, sz, hIcons, ids, 1, 0);
            if (count > 0 && hIcons[0] != IntPtr.Zero) {
                try {
                    using (Icon ico = Icon.FromHandle(hIcons[0])) {
                        Bitmap bmp = ico.ToBitmap();
                        if (bmp != null && bmp.Width >= 32) {
                            return bmp;
                        }
                        if (bmp != null) bmp.Dispose();
                    }
                } finally {
                    DestroyIcon(hIcons[0]);
                }
            }
        }
        using (Icon fallback = Icon.ExtractAssociatedIcon(path)) {
            if (fallback != null) {
                return fallback.ToBitmap();
            }
        }
        return null;
    }
}
"@
Add-Type -TypeDefinition $code -ReferencedAssemblies System.Drawing
[Console]::InputEncoding = [System.Text.Encoding]::UTF8
$jobs = [Console]::In.ReadToEnd() | ConvertFrom-Json
foreach ($j in $jobs) {
  try {
    $bmp = [HiResIconExtractor]::ExtractBest($j.exePath)
    if ($bmp) {
      $bmp.Save($j.outFile, [System.Drawing.Imaging.ImageFormat]::Png)
      $bmp.Dispose()
    }
  } catch {}
}
`
		inBytes, _ := json.Marshal(pending)
		cctx, cancel := context.WithTimeout(ctx, 16*time.Second)
		defer cancel()
		cmd := exec.CommandContext(cctx, "powershell", "-NoProfile", "-NonInteractive", "-Command", ps)
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		cmd.Stdin = bytes.NewReader(inBytes)
		_ = cmd.Run()

		for _, j := range pending {
			raw, err := os.ReadFile(j.OutFile)
			if err != nil || len(raw) <= 50 {
				continue
			}
			if normalized, err := normalizeAppIconPNG(raw); err == nil && len(normalized) > 50 {
				_ = os.WriteFile(j.OutFile, normalized, 0o644)
				raw = normalized
			}
			result[j.AppID] = "data:image/png;base64," + base64.StdEncoding.EncodeToString(raw)
		}
	}

	return result
}
