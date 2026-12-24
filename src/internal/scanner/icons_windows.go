//go:build windows

package scanner

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// ExtractAppIconsBatch 批量提取本地 .exe 的高清 Windows 图标（优先 128px/64px），
// 并自动裁切图标自带的透明留白、识别满幅方块图标（如 Adobe Ps/LrC）实现满幅显示，缓存为 96x96 PNG。
// 返回 map[appId]"data:image/png;base64,..."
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
		// 跳过 WindowsApps 0 字节执行别名（无内嵌图标资源）
		if strings.Contains(strings.ToLower(exe), `\microsoft\windowsapps\`) {
			continue
		}
		sum := sha1.Sum([]byte(strings.ToLower(exe)))
		// v2_ 前缀确保旧版 32x32 带白边缓存自动刷新为新版高清满幅裁切图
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
		// 使用 Win32 PrivateExtractIconsW 优先提取 128x128 / 64x64 高清图标，兜底 ExtractAssociatedIcon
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
			// Go 侧做像素级自动裁边与视觉满幅归一化，再回写到磁盘缓存
			if normalized, err := normalizeAppIconPNG(raw); err == nil && len(normalized) > 50 {
				_ = os.WriteFile(j.OutFile, normalized, 0o644)
				raw = normalized
			}
			result[j.AppID] = "data:image/png;base64," + base64.StdEncoding.EncodeToString(raw)
		}
	}

	return result
}

// normalizeAppIconPNG 裁掉 .exe 图标内部多余的透明边距，并区分两类图标：
// 1) 满幅圆角/方块图标（如 Adobe Ps/LrC、CAD、微信等）：100% 铺满 96x96 画布，配合前端零内边距超椭圆裁切呈现原生苹果级满幅效果；
// 2) 异形镂空 Logo（如 Git 菱形、Antigravity、鲸鱼等）：去死边后等比放大居中占画布 82%，保留克制光学呼吸边距。
func normalizeAppIconPNG(raw []byte) ([]byte, error) {
	src, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	b := src.Bounds()
	minX, minY := b.Max.X, b.Max.Y
	maxX, maxY := b.Min.X, b.Min.Y

	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			_, _, _, a := src.At(x, y).RGBA()
			if a>>8 >= 20 {
				if x < minX {
					minX = x
				}
				if y < minY {
					minY = y
				}
				if x > maxX {
					maxX = x
				}
				if y > maxY {
					maxY = y
				}
			}
		}
	}
	if maxX <= minX || maxY <= minY {
		return raw, nil
	}

	bw := maxX - minX + 1
	bh := maxY - minY + 1

	// 统计裁切框内不透明像素占比，判断是否属于方块/圆角矩形满幅图标
	opaque := 0
	for y := minY; y <= maxY; y++ {
		for x := minX; x <= maxX; x++ {
			_, _, _, a := src.At(x, y).RGBA()
			if a>>8 >= 200 {
				opaque++
			}
		}
	}
	fillRatio := float64(opaque) / float64(bw*bh)
	aspect := float64(bw) / float64(bh)
	isFullBleedTile := fillRatio >= 0.78 && aspect >= 0.84 && aspect <= 1.19

	const outSize = 96
	dst := image.NewNRGBA(image.Rect(0, 0, outSize, outSize))

	if isFullBleedTile {
		// 满幅图标：轻微内缩 1px 消除抗锯齿毛边，铺满整个 96x96 画布
		sx0, sy0, sx1, sy1 := float64(minX), float64(minY), float64(maxX), float64(maxY)
		if bw >= 32 && bh >= 32 {
			sx0 += 1
			sy0 += 1
			sx1 -= 1
			sy1 -= 1
		}
		cropW := sx1 - sx0
		cropH := sy1 - sy0
		for y := 0; y < outSize; y++ {
			v := (float64(y) + 0.5) / float64(outSize)
			sy := sy0 + v*cropH
			for x := 0; x < outSize; x++ {
				u := (float64(x) + 0.5) / float64(outSize)
				sx := sx0 + u*cropW
				dst.SetNRGBA(x, y, sampleBilinearNRGBA(src, sx, sy))
			}
		}
	} else {
		// 异形镂空图标：裁掉原图标自带大黑边/透明边，按最大边等比缩放到画布 82% 并居中
		const targetSpan = float64(outSize) * 0.82
		scale := targetSpan / math.Max(float64(bw), float64(bh))
		drawW := float64(bw) * scale
		drawH := float64(bh) * scale
		offX := (float64(outSize) - drawW) / 2.0
		offY := (float64(outSize) - drawH) / 2.0

		for y := 0; y < outSize; y++ {
			py := float64(y) + 0.5
			if py < offY || py > offY+drawH {
				continue
			}
			sy := float64(minY) + ((py-offY)/drawH)*float64(bh-1)
			for x := 0; x < outSize; x++ {
				px := float64(x) + 0.5
				if px < offX || px > offX+drawW {
					continue
				}
				sx := float64(minX) + ((px-offX)/drawW)*float64(bw-1)
				dst.SetNRGBA(x, y, sampleBilinearNRGBA(src, sx, sy))
			}
		}
	}

	var buf bytes.Buffer
	if err := png.Encode(&buf, dst); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func sampleBilinearNRGBA(img image.Image, fx, fy float64) color.NRGBA {
	b := img.Bounds()
	x0 := int(math.Floor(fx))
	y0 := int(math.Floor(fy))
	x1 := x0 + 1
	y1 := y0 + 1
	if x0 < b.Min.X {
		x0 = b.Min.X
	}
	if y0 < b.Min.Y {
		y0 = b.Min.Y
	}
	if x1 >= b.Max.X {
		x1 = b.Max.X - 1
	}
	if y1 >= b.Max.Y {
		y1 = b.Max.Y - 1
	}
	tx := fx - float64(x0)
	ty := fy - float64(y0)
	if tx < 0 {
		tx = 0
	}
	if ty < 0 {
		ty = 0
	}

	c00 := color.NRGBAModel.Convert(img.At(x0, y0)).(color.NRGBA)
	c10 := color.NRGBAModel.Convert(img.At(x1, y0)).(color.NRGBA)
	c01 := color.NRGBAModel.Convert(img.At(x0, y1)).(color.NRGBA)
	c11 := color.NRGBAModel.Convert(img.At(x1, y1)).(color.NRGBA)

	// 预乘 Alpha 双线性插值，避免透明边缘发黑
	w00 := (1 - tx) * (1 - ty)
	w10 := tx * (1 - ty)
	w01 := (1 - tx) * ty
	w11 := tx * ty

	a00 := float64(c00.A) * w00
	a10 := float64(c10.A) * w10
	a01 := float64(c01.A) * w01
	a11 := float64(c11.A) * w11
	aSum := a00 + a10 + a01 + a11
	if aSum < 1.0 {
		return color.NRGBA{}
	}
	r := (float64(c00.R)*a00 + float64(c10.R)*a10 + float64(c01.R)*a01 + float64(c11.R)*a11) / aSum
	g := (float64(c00.G)*a00 + float64(c10.G)*a10 + float64(c01.G)*a01 + float64(c11.G)*a11) / aSum
	bl := (float64(c00.B)*a00 + float64(c10.B)*a10 + float64(c01.B)*a01 + float64(c11.B)*a11) / aSum

	return color.NRGBA{
		R: uint8(math.Round(r)),
		G: uint8(math.Round(g)),
		B: uint8(math.Round(bl)),
		A: uint8(math.Min(255, math.Round(aSum))),
	}
}

// CompactIconsForTransfer 将本地提取的 96x96 PNG 图标批量缩放为紧凑高清版（如 48x48），
// 单图标约 2~3KB，既能保证配对后对方界面清晰呈现所有真实 Logo，又能秒级通过局域网或加密中继传输。
func CompactIconsForTransfer(icons map[string]string, targetSize int, maxIcons int) map[string]string {
	if len(icons) == 0 {
		return nil
	}
	if targetSize <= 0 {
		targetSize = 48
	}
	out := make(map[string]string, len(icons))
	count := 0
	for appID, dataURL := range icons {
		if maxIcons > 0 && count >= maxIcons {
			break
		}
		if compact := resizePNGDataURL(dataURL, targetSize); compact != "" {
			out[appID] = compact
			count++
		}
	}
	return out
}

func resizePNGDataURL(dataURL string, outSize int) string {
	const prefix = "data:image/png;base64,"
	if !strings.HasPrefix(dataURL, prefix) {
		return ""
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(dataURL, prefix))
	if err != nil || len(raw) < 32 {
		return ""
	}
	src, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		return ""
	}
	b := src.Bounds()
	if b.Dx() <= outSize && b.Dy() <= outSize {
		return dataURL
	}

	dst := image.NewNRGBA(image.Rect(0, 0, outSize, outSize))
	bw := float64(b.Dx() - 1)
	bh := float64(b.Dy() - 1)
	if bw < 0 {
		bw = 0
	}
	if bh < 0 {
		bh = 0
	}
	for y := 0; y < outSize; y++ {
		sy := float64(b.Min.Y) + (float64(y)+0.5)/float64(outSize)*bh
		for x := 0; x < outSize; x++ {
			sx := float64(b.Min.X) + (float64(x)+0.5)/float64(outSize)*bw
			dst.SetNRGBA(x, y, sampleBilinearNRGBA(src, sx, sy))
		}
	}

	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestCompression}
	if err := enc.Encode(&buf, dst); err != nil {
		return dataURL
	}
	if buf.Len() >= len(raw) {
		return dataURL
	}
	return prefix + base64.StdEncoding.EncodeToString(buf.Bytes())
}
