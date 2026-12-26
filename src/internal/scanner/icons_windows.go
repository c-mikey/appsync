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
	"path/filepath"
	"slices"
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
	if local := localIconPath(expandWindowsEnv(strings.Trim(path, "\""))); local != "" {
		return local, int32(index)
	}
	return "", 0
}

func localIconPath(path string) string {
	if !filepath.IsAbs(path) || len(filepath.VolumeName(path)) != 2 || strings.ContainsAny(path[2:], `:"<>|?*`) {
		return ""
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".ico", ".dll", ".exe":
		return filepath.Clean(path)
	}
	return ""
}

func iconFingerprint(path string, index int32) string {
	if path == "" {
		return ""
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return ""
	}
	return strings.ToLower(path) + "|" + strconv.Itoa(int(index)) + "|" +
		strconv.FormatInt(info.ModTime().UnixNano(), 10) + "|" + strconv.FormatInt(info.Size(), 10)
}

type iconReference struct {
	Path  string `json:"path"`
	Index int32  `json:"index"`
}

func shortcutIconReference(sources []string, exe string) iconReference {
	var selected iconReference
	for _, source := range sources {
		path, index := iconResource(source)
		if path == "" || (index == 0 && strings.EqualFold(path, exe)) {
			continue
		}
		// Different custom icons for one executable may represent different launchers.
		if selected.Path != "" && (!strings.EqualFold(selected.Path, path) || selected.Index != index) {
			return iconReference{}
		}
		selected = iconReference{path, index}
	}
	return selected
}

func desktopIconReferences(meta LocalAppMeta) ([]iconReference, string) {
	resource, index := iconResource(meta.DisplayIcon)
	exe := localIconPath(strings.TrimSpace(meta.RawExePath))
	if !strings.EqualFold(filepath.Ext(exe), ".exe") ||
		strings.Contains(strings.ToLower(exe), `\microsoft\windowsapps\`) {
		exe = ""
	}
	candidates := []iconReference{{resource, index}, {exe, 0}}
	if exe != "" && iconFingerprint(exe, 0) != "" {
		candidates = append(candidates, shortcutIconReference(meta.ShortcutIconSources, exe))
	}
	var references []iconReference
	var fingerprints []string
	for _, ref := range candidates {
		stamp := iconFingerprint(ref.Path, ref.Index)
		if stamp == "" || slices.Contains(fingerprints, stamp) {
			continue
		}
		references = append(references, ref)
		fingerprints = append(fingerprints, stamp)
	}
	return references, strings.Join(fingerprints, "|")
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
		if st, err := os.Lstat(candidate); err != nil || !st.Mode().IsRegular() || st.Size() > maxIconPNGSize {
			continue
		}
		if raw, err := os.ReadFile(candidate); err == nil && usableIconPNG(raw) {
			if normalized, err := normalizeAppIconPNG(raw); err == nil && usableIconPNG(normalized) {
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
		Cache     string          `json:"-"`
		StartID   string          `json:"startId"`
		Resources []iconReference `json:"resources"`
		OutFile   string          `json:"outFile"`
	}
	var pending []pendingJob
	owners := make(map[string][]string)

	for appID, meta := range metaMap {
		var job pendingJob
		var key string
		if family, _ := parseMSIXAppID(meta.StartID); family != "" && strings.EqualFold(family, meta.MSIXFamily) {
			job.StartID = meta.StartID
			key = "start|" + meta.StartID + "|" + meta.PackageVersion + "|" + meta.DisplayIcon
		} else {
			job.Resources, key = desktopIconReferences(meta)
		}
		if key == "" {
			continue
		}
		sum := sha1.Sum([]byte(key))
		iconFile := filepath.Join(cacheDir, "v4_"+hex.EncodeToString(sum[:8])+".png")
		if raw, err := os.ReadFile(iconFile); err == nil && usableIconPNG(raw) {
			result[appID] = iconDataPrefix + base64.StdEncoding.EncodeToString(raw)
			continue
		}
		if job.StartID != "" {
			if raw := packageLogo(meta.DisplayIcon); len(raw) > 0 {
				_ = os.WriteFile(iconFile, raw, 0o644)
				result[appID] = iconDataPrefix + base64.StdEncoding.EncodeToString(raw)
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
        int[] sizes = new int[] { 128, 64, 48, 32, 16 };
        foreach (int sz in sizes) {
            IntPtr[] hIcons = new IntPtr[1];
            uint[] ids = new uint[1];
            uint count = PrivateExtractIcons(path, index, sz, sz, hIcons, ids, 1, 0);
            if (count == 1 && hIcons[0] != IntPtr.Zero) {
                try {
                    using (Icon ico = Icon.FromHandle(hIcons[0])) {
                        return ico.ToBitmap();
                    }
                } finally {
                    DestroyIcon(hIcons[0]);
                }
            }
        }
        return null;
    }
}
"@
Add-Type -TypeDefinition $code -ReferencedAssemblies System.Drawing
[Console]::InputEncoding = [System.Text.Encoding]::UTF8
$jobs = [Console]::In.ReadToEnd() | ConvertFrom-Json
function Save-Icon([string]$path, [int]$index, [string]$id, [string]$outFile) {
  $bmp = $null
  try {
    if ($id) {
      $bmp = [HiResIconExtractor]::StartIcon($id)
    } else {
      $bmp = [HiResIconExtractor]::ExtractBest($path, $index)
    }
    if ($bmp) { $bmp.Save($outFile, [System.Drawing.Imaging.ImageFormat]::Png) }
  } catch {} finally { if ($bmp) { $bmp.Dispose() } }
}
foreach ($j in $jobs) {
  if ($j.startId) {
    Save-Icon -id $j.startId -outFile ($j.outFile + '.0')
  } else {
    for ($i = 0; $i -lt $j.resources.Count; $i++) {
      $ref = $j.resources[$i]
      Save-Icon -path $ref.path -index $ref.index -outFile ($j.outFile + '.' + $i)
    }
  }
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
			for i := range max(1, len(j.Resources)) {
				path := j.OutFile + "." + strconv.Itoa(i)
				raw, err := os.ReadFile(path)
				if err != nil || !usableIconPNG(raw) {
					continue
				}
				normalized, err := normalizeAppIconPNG(raw)
				if err != nil || !usableIconPNG(normalized) {
					continue
				}
				if os.WriteFile(path, normalized, 0o644) == nil {
					_ = os.Rename(path, j.Cache)
				}
				url := iconDataPrefix + base64.StdEncoding.EncodeToString(normalized)
				for _, id := range owners[j.Cache] {
					result[id] = url
				}
				break
			}
		}
	}

	return result
}
