package app

import (
	"fmt"
	"image"
	"image/draw"
	_ "image/gif"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"

	xdraw "golang.org/x/image/draw"
)

func removeNearWhiteBackground(src image.Image) image.Image {
	b := src.Bounds()
	type p struct {
		r, g, bb uint8
		bg       bool
	}
	w, h := b.Dx(), b.Dy()
	grid := make([]p, w*h)
	idx := func(x, y int) int { return (y-b.Min.Y)*w + (x - b.Min.X) }
	srcRGBA := image.NewNRGBA(b)
	draw.Draw(srcRGBA, b, src, b.Min, draw.Src)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			i := srcRGBA.PixOffset(x, y)
			r, g, bb, a := srcRGBA.Pix[i+0], srcRGBA.Pix[i+1], srcRGBA.Pix[i+2], srcRGBA.Pix[i+3]
			k := idx(x, y)
			if a == 0 {
				grid[k] = p{bg: true}
				continue
			}
			rf, gf, bf := float64(r), float64(g), float64(bb)
			maxc, minc := rf, rf
			if gf > maxc {
				maxc = gf
			}
			if bf > maxc {
				maxc = bf
			}
			if gf < minc {
				minc = gf
			}
			if bf < minc {
				minc = bf
			}
			bright := (rf + gf + bf) / 3
			sat := maxc - minc
			grid[k] = p{r: r, g: g, bb: bb, bg: bright >= 240 && sat <= 20}
		}
	}
	// flood-fill background from border only
	q := make([]int, 0, w*h)
	seen := make([]bool, len(grid))
	push := func(x, y int) {
		if x < b.Min.X || x >= b.Max.X || y < b.Min.Y || y >= b.Max.Y {
			return
		}
		k := idx(x, y)
		if seen[k] || !grid[k].bg {
			return
		}
		seen[k] = true
		q = append(q, k)
	}
	for x := b.Min.X; x < b.Max.X; x++ {
		push(x, b.Min.Y)
		push(x, b.Max.Y-1)
	}
	for y := b.Min.Y; y < b.Max.Y; y++ {
		push(b.Min.X, y)
		push(b.Max.X-1, y)
	}
	for head := 0; head < len(q); head++ {
		k := q[head]
		x := b.Min.X + (k % w)
		y := b.Min.Y + (k / w)
		push(x+1, y)
		push(x-1, y)
		push(x, y+1)
		push(x, y-1)
	}
	out := image.NewNRGBA(b)
	draw.Draw(out, b, src, b.Min, draw.Src)
	for k := range grid {
		if !seen[k] {
			continue
		}
		x := b.Min.X + (k % w)
		y := b.Min.Y + (k / w)
		i := out.PixOffset(x, y)
		out.Pix[i+3] = 0
	}
	// edge decontamination to remove white halo
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			i := out.PixOffset(x, y)
			a := out.Pix[i+3]
			if a == 0 {
				continue
			}
			near := false
			for dy := -1; dy <= 1 && !near; dy++ {
				for dx := -1; dx <= 1; dx++ {
					if dx == 0 && dy == 0 {
						continue
					}
					nx, ny := x+dx, y+dy
					if nx < b.Min.X || nx >= b.Max.X || ny < b.Min.Y || ny >= b.Max.Y {
						near = true
						break
					}
					if seen[idx(nx, ny)] {
						near = true
						break
					}
				}
			}
			if !near {
				continue
			}
			r, g, bb := float64(out.Pix[i+0]), float64(out.Pix[i+1]), float64(out.Pix[i+2])
			maxc, minc := r, r
			if g > maxc {
				maxc = g
			}
			if bb > maxc {
				maxc = bb
			}
			if g < minc {
				minc = g
			}
			if bb < minc {
				minc = bb
			}
			bright := (r + g + bb) / 3
			sat := maxc - minc
			if bright < 200 || sat > 35 {
				continue
			}
			cov := (255.0 - bright) / 55.0
			if cov < 0.15 {
				cov = 0.15
			}
			if cov > 1 {
				cov = 1
			}
			for _, c := range []*float64{&r, &g, &bb} {
				nc := (*c - 255*(1-cov)) / cov
				if nc < 0 {
					nc = 0
				}
				if nc > 255 {
					nc = 255
				}
				*c = nc
			}
			na := float64(a) * cov
			if na < 0 {
				na = 0
			}
			if na > 255 {
				na = 255
			}
			out.Pix[i+0], out.Pix[i+1], out.Pix[i+2], out.Pix[i+3] = uint8(r), uint8(g), uint8(bb), uint8(na)
		}
	}
	return out
}

func OverlayLogo(imagePath, logoPath string) (string, error) {
	if strings.TrimSpace(imagePath) == "" || strings.TrimSpace(logoPath) == "" {
		return imagePath, nil
	}
	baseFile, err := os.Open(imagePath)
	if err != nil {
		return "", err
	}
	defer baseFile.Close()
	base, _, err := image.Decode(baseFile)
	if err != nil {
		return "", fmt.Errorf("decode base image: %w", err)
	}
	logoFile, err := os.Open(logoPath)
	if err != nil {
		return "", err
	}
	defer logoFile.Close()
	logo, _, err := image.Decode(logoFile)
	if err != nil {
		return "", fmt.Errorf("decode logo: %w", err)
	}
	logo = removeNearWhiteBackground(logo)

	bounds := base.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	if w <= 0 || h <= 0 {
		return imagePath, nil
	}
	targetW := w / 7
	if targetW < 90 {
		targetW = 90
	}
	if targetW > 220 {
		targetW = 220
	}
	lb := logo.Bounds()
	aspect := float64(lb.Dy()) / float64(lb.Dx())
	targetH := int(float64(targetW) * aspect)
	if targetH < 1 {
		targetH = 1
	}
	resized := image.NewRGBA(image.Rect(0, 0, targetW, targetH))
	xdraw.CatmullRom.Scale(resized, resized.Bounds(), logo, lb, draw.Over, nil)

	margin := w / 40
	if margin < 18 {
		margin = 18
	}
	x := margin
	y := margin
	dst := image.NewRGBA(bounds)
	draw.Draw(dst, bounds, base, bounds.Min, draw.Src)
	draw.Draw(dst, image.Rect(x, y, x+targetW, y+targetH), resized, image.Point{}, draw.Over)

	ext := strings.ToLower(filepath.Ext(imagePath))
	outPath := strings.TrimSuffix(imagePath, ext) + "-logo" + ext
	out, err := os.Create(outPath)
	if err != nil {
		return "", err
	}
	defer out.Close()
	switch ext {
	case ".png":
		err = png.Encode(out, dst)
	default:
		err = jpeg.Encode(out, dst, &jpeg.Options{Quality: 92})
	}
	if err != nil {
		return "", err
	}
	return outPath, nil
}
