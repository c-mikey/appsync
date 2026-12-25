//go:build windows

package scanner

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"image/png"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// DisplayIcon is an icon resource reference, never an executable entry point.
func iconResource(raw string) (string, int32) {
	path := strings.TrimSpace(raw)
	var index int64
	if comma := strings.LastIndexByte(path, ','); comma >= 0 {
		if n, err := strconv.ParseInt(strings.TrimSpace(path[comma+1:]), 10, 32); err == nil {
			path, index = strings.TrimSpace(path[:comma]), n
		}
	}
	path = expandWindowsEnv(strings.Trim(path, "\""))
	if !filepath.IsAbs(path) || len(filepath.VolumeName(path)) != 2 || strings.ContainsAny(path[2:], ":\"") {
		return "", 0
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".ico", ".dll", ".exe":
		return filepath.Clean(path), int32(index)
	}
	return "", 0
}

func iconFingerprint(path string, index int32) string {
	if path == "" {
		return ""
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return ""
	}
	return strings.ToLower(path) + "|" + strconv.Itoa(int(index)) + "|" + strconv.FormatInt(info.ModTime().UnixNano(), 10)
}

// Prefer an unplated resource from this exact app's manifest. The shell
// sometimes pads a small icon with a full, solid-color Start tile.
func packageLogo(path string) []byte {
	if path == "" {
		return nil
	}
	base := strings.TrimSuffix(path, filepath.Ext(path))
	for _, suffix := range []string{
		".targetsize-256_altform-unplated", ".targetsize-128_altform-unplated",
		".targetsize-96_altform-unplated", ".targetsize-256", ".targetsize-128",
		".targetsize-96", ".scale-400", ".scale-200", "", ".scale-100",
	} {
		candidate := base + suffix + ".png"
		if st, err := os.Lstat(candidate); err != nil || !st.Mode().IsRegular() || st.Size() > 2<<20 {
			continue
		}
		if raw, err := os.ReadFile(candidate); err == nil && validIconPNG(raw) {
			if normalized, err := normalizeAppIconPNG(raw); err == nil {
				return normalized
			}
		}
	}
	return nil
}

// ExtractAppIconsBatch 从 Windows 开始菜单、注册表图标资源或主程序提取图标。
// 同一图标资源只提取、缩放和缓存一次，不将图标路径用作程序入口。
func ExtractAppIconsBatch(ctx context.Context, cacheDir string, metaMap map[string]LocalAppMeta) map[string]string {
	result := make(map[string]string, len(metaMap))
	if len(metaMap) == 0 {
		return result
	}
	_ = os.MkdirAll(cacheDir, 0o755)

	type pendingJob struct {
		Cache    string `json:"-"`
		StartID  string `json:"startId"`
		Resource string `json:"resource"`
		Index    int32  `json:"index"`
		ExePath  string `json:"exePath"`
		OutFile  string `json:"outFile"`
	}
	var pending []pendingJob
	owners := make(map[string][]string)

	for appID, meta := range metaMap {
		exe := strings.TrimSpace(meta.RawExePath)
		var job pendingJob
		var key string
		if family, _ := parseMSIXAppID(meta.StartID); family != "" && strings.EqualFold(family, meta.MSIXFamily) {
			job.StartID = meta.StartID
			key = "start|" + meta.StartID + "|" + meta.PackageVersion + "|" + meta.DisplayIcon
		} else {
			resource, index := iconResource(meta.DisplayIcon)
			if stamp := iconFingerprint(resource, index); stamp != "" {
				job.Resource, job.Index, key = resource, index, stamp
			}
			if !strings.Contains(strings.ToLower(exe), `\microsoft\windowsapps\`) &&
				(index != 0 || !strings.EqualFold(exe, job.Resource)) {
				if stamp := iconFingerprint(exe, 0); stamp != "" {
					job.ExePath = exe
					key += "|" + stamp
				}
			}
		}
		if key == "" {
			continue
		}
		sum := sha1.Sum([]byte(key))
		iconFile := filepath.Join(cacheDir, "v3_"+hex.EncodeToString(sum[:8])+".png")
		if raw, err := os.ReadFile(iconFile); err == nil && validIconPNG(raw) {
			result[appID] = "data:image/png;base64," + base64.StdEncoding.EncodeToString(raw)
			continue
		}
		if job.StartID != "" {
			if raw := packageLogo(meta.DisplayIcon); len(raw) > 0 {
				_ = os.WriteFile(iconFile, raw, 0o644)
				result[appID] = "data:image/png;base64," + base64.StdEncoding.EncodeToString(raw)
				continue
			}
		}
		owners[iconFile] = append(owners[iconFile], appID)
		if len(owners[iconFile]) > 1 {
			continue
		}
		job.Cache = iconFile
		pending = append(pending, job)
	}

	if len(pending) > 0 {
		const ps = `
Add-Type -AssemblyName System.Drawing
$code = @"
using System;
using System.Drawing;
using System.Runtime.InteropServices;

public static class HiResIconExtractor {
    [ComImport, Guid("bcc18b79-ba16-442f-80c4-8a59c30c463b"), InterfaceType(ComInterfaceType.InterfaceIsIUnknown)]
    interface IShellItemImageFactory {
        void GetImage(Size size, uint flags, out IntPtr bitmap);
    }
    [DllImport("shell32.dll", CharSet = CharSet.Unicode, PreserveSig = false)]
    static extern void SHCreateItemFromParsingName(string name, IntPtr context, ref Guid iid,
        [MarshalAs(UnmanagedType.Interface)] out IShellItemImageFactory item);
    [DllImport("gdi32.dll")]
    static extern bool DeleteObject(IntPtr handle);

    public static Bitmap StartIcon(string id) {
        Guid iid = typeof(IShellItemImageFactory).GUID;
        IShellItemImageFactory item;
        SHCreateItemFromParsingName(@"shell:AppsFolder\" + id, IntPtr.Zero, ref iid, out item);
        IntPtr handle = IntPtr.Zero;
        try {
            item.GetImage(new Size(128, 128), 4, out handle); // SIIGBF_ICONONLY
            using (Bitmap src = Image.FromHbitmap(handle)) {
                if (Image.GetPixelFormatSize(src.PixelFormat) != 32) return new Bitmap(src);
                var rect = new Rectangle(0, 0, src.Width, src.Height);
                var data = src.LockBits(rect, System.Drawing.Imaging.ImageLockMode.ReadOnly, src.PixelFormat);
                try {
                    using (var argb = new Bitmap(src.Width, src.Height, data.Stride,
                            System.Drawing.Imaging.PixelFormat.Format32bppPArgb, data.Scan0)) {
                        return new Bitmap(argb);
                    }
                } finally { src.UnlockBits(data); }
            }
        } finally {
            if (handle != IntPtr.Zero) DeleteObject(handle);
            Marshal.ReleaseComObject(item);
        }
    }

    [DllImport("user32.dll", CharSet = CharSet.Unicode)]
    private static extern uint PrivateExtractIcons(
        string szFileName, int nIconIndex, int cxIcon, int cyIcon,
        IntPtr[] phicon, uint[] piconid, uint nIcons, uint flags);

    [DllImport("user32.dll", SetLastError = true)]
    private static extern bool DestroyIcon(IntPtr hIcon);

    public static Bitmap ExtractBest(string path, int index) {
        int[] sizes = new int[] { 128, 64, 48 };
        foreach (int sz in sizes) {
            IntPtr[] hIcons = new IntPtr[1];
            uint[] ids = new uint[1];
            uint count = PrivateExtractIcons(path, index, sz, sz, hIcons, ids, 1, 0);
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
        if (index == 0 && path.EndsWith(".exe", StringComparison.OrdinalIgnoreCase)) {
            using (Icon fallback = Icon.ExtractAssociatedIcon(path)) {
                if (fallback != null) return fallback.ToBitmap();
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
  $bmp = $null
  try {
    if ($j.startId) { $bmp = [HiResIconExtractor]::StartIcon($j.startId) }
    if ($j.resource) {
      try { $bmp = [HiResIconExtractor]::ExtractBest($j.resource, $j.index) } catch {}
    }
    if (!$bmp -and $j.exePath) { $bmp = [HiResIconExtractor]::ExtractBest($j.exePath, 0) }
    if ($bmp) {
      $bmp.Save($j.outFile, [System.Drawing.Imaging.ImageFormat]::Png)
    }
  } catch {} finally { if ($bmp) { $bmp.Dispose() } }
}
`
		// Never expose a partial or unnormalized image to another concurrent scan.
		temp, err := os.MkdirTemp(cacheDir, "extract-")
		if err != nil {
			return result
		}
		defer os.RemoveAll(temp)
		for i := range pending {
			pending[i].OutFile = filepath.Join(temp, filepath.Base(pending[i].Cache))
		}
		inBytes, _ := json.Marshal(pending)
		cctx, cancel := context.WithTimeout(ctx, 16*time.Second)
		defer cancel()
		cmd := hiddenPSCmd(cctx, ps)
		cmd.Stdin = bytes.NewReader(inBytes)
		_ = cmd.Run()

		for _, j := range pending {
			raw, err := os.ReadFile(j.OutFile)
			if err != nil || !validIconPNG(raw) {
				continue
			}
			normalized, err := normalizeAppIconPNG(raw)
			if err != nil {
				continue
			}
			if os.WriteFile(j.OutFile, normalized, 0o644) == nil {
				_ = os.Rename(j.OutFile, j.Cache)
			}
			url := "data:image/png;base64," + base64.StdEncoding.EncodeToString(normalized)
			for _, id := range owners[j.Cache] {
				result[id] = url
			}
		}
	}

	return result
}

func validIconPNG(raw []byte) bool {
	cfg, err := png.DecodeConfig(bytes.NewReader(raw))
	if err != nil || cfg.Width > 512 || cfg.Height > 512 {
		return false
	}
	img, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		return false
	}
	for y := 0; y < cfg.Height; y++ {
		for x := 0; x < cfg.Width; x++ {
			if _, _, _, alpha := img.At(x, y).RGBA(); alpha > 0x2000 {
				return true
			}
		}
	}
	return false
}
