package main

import (
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"slices"

	"github.com/capstan-operator/capstan/internal/ui/banner"
)

const (
	objectGain      = 1.3
	objectPower     = 0.55
	backgroundGain  = 1.1
	bayerBias       = 0.46875
	backgroundPower = 2.2
)

var bayer = [16]float64{
	0, 8, 2, 10,
	12, 4, 14, 6,
	3, 11, 1, 9,
	15, 7, 13, 5,
}

var dotBits = [4][2]byte{
	{0x01, 0x08},
	{0x02, 0x10},
	{0x04, 0x20},
	{0x40, 0x80},
}

type gains struct {
	object     float64
	background float64
}

func loadGray(path string) (*image.Gray, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	img, err := png.Decode(file)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	bounds := img.Bounds()
	gray := image.NewGray(bounds)
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			r, _, _, _ := img.At(x, y).RGBA()
			gray.SetGray(x, y, color.Gray{Y: uint8(r >> 8)})
		}
	}

	return gray, nil
}

func noise(x, y int) float64 {
	h := uint32(x)*374761393 + uint32(y)*668265263
	h = (h ^ h>>13) * 1274126177
	h ^= h >> 16

	return float64(h&0xffff) / 0x10000
}

func lit(level float64, x, y int) bool {
	return level+bayer[(y%4)*4+x%4]/16-bayerBias >= 0.5
}

type zone int

const (
	open zone = iota
	halo
	body
)

func zones(mask *image.Gray, rows, cols int) []zone {
	out := make([]zone, rows*cols)
	for y := range rows * 4 {
		for x := range cols * 2 {
			if mask.GrayAt(x, y).Y > 127 {
				out[(y/4)*cols+x/2] = body
			}
		}
	}
	marked := slices.Clone(out)
	for cell, z := range marked {
		if z == body {
			markHalo(out, cell/cols, cell%cols, rows, cols)
		}
	}

	return out
}

func markHalo(out []zone, row, col, rows, cols int) {
	for r := max(row-1, 0); r <= min(row+1, rows-1); r++ {
		for c := max(col-1, 0); c <= min(col+1, cols-1); c++ {
			if out[r*cols+c] == open {
				out[r*cols+c] = halo
			}
		}
	}
}

func convertCell(scene, mask *image.Gray, row, col int, z zone, limits gains) (kind, pattern byte) {
	if z == halo {
		return 0, 0
	}
	for dy := range 4 {
		for dx := range 2 {
			x, y := col*2+dx, row*4+dy
			level := float64(scene.GrayAt(x, y).Y) / 255
			if z == body {
				if mask.GrayAt(x, y).Y > 127 && lit(min(math.Pow(level, objectPower)*limits.object, 1), x, y) {
					pattern |= dotBits[dy][dx]
				}
			} else if math.Pow(min(level*limits.background, 1), backgroundPower) > noise(x, y) {
				pattern |= dotBits[dy][dx]
			}
		}
	}
	switch {
	case pattern == 0:
		return 0, 0
	case z == body:
		return banner.KindBraille, pattern
	default:
		return banner.KindBraille | banner.KindDim, pattern
	}
}

func convertFrame(scene, mask *image.Gray, rows, cols int, limits gains) banner.Frame {
	size := rows * cols
	out := banner.Frame{Kinds: make([]byte, size), Codes: make([]byte, size)}
	cells := zones(mask, rows, cols)
	for row := range rows {
		for col := range cols {
			out.Kinds[row*cols+col], out.Codes[row*cols+col] = convertCell(scene, mask, row, col, cells[row*cols+col], limits)
		}
	}

	return out
}

func convertSize(dir string, size renderSize, frames int, limits gains) (banner.Drawing, error) {
	d := banner.Drawing{Rows: size.Rows, Cols: size.Cols}
	folder := filepath.Join(dir, fmt.Sprint(size.Cols))
	taken := make([]bool, size.Rows*size.Cols)
	for i := range frames {
		scene, err := loadGray(filepath.Join(folder, fmt.Sprintf("scene-%02d.png", i)))
		if err != nil {
			return d, err
		}
		mask, err := loadGray(filepath.Join(folder, fmt.Sprintf("mask-%02d.png", i)))
		if err != nil {
			return d, err
		}
		if scene.Bounds() != image.Rect(0, 0, size.Cols*2, size.Rows*4) || mask.Bounds() != scene.Bounds() {
			return d, fmt.Errorf("frame %d: image is %v, want %dx%d", i, scene.Bounds(), size.Cols*2, size.Rows*4)
		}
		markObject(taken, mask, size.Rows, size.Cols)
		d.Frames = append(d.Frames, convertFrame(scene, mask, size.Rows, size.Cols, limits))
	}
	var err error
	d.Tagline, d.Version, err = placeText(taken, size.Rows, size.Cols)
	if err != nil {
		return d, fmt.Errorf("%dx%d: %w", size.Cols, size.Rows, err)
	}

	return d, nil
}
