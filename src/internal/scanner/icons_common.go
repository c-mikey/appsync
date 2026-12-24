package scanner

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"math"
	"strings"
)

// normalizeAppIconPNG 裁掉图标内部多余的透明边距，并区分两类图标：
// 1) 满幅圆角/方块图标：100% 铺满 96x96 画布；
// 2) 异形镂空 Logo：去死边后等比放大居中占画布 82%，保留光学呼吸边距。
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

// CompactIconsForTransfer 将本地提取的 96x96 PNG 图标批量缩放为紧凑高清版（如 48x48），用于双机配对传输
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
