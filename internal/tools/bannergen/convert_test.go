package main

import (
	"image"
	"image/color"
	"math/bits"
	"testing"

	"github.com/capstan-operator/capstan/internal/ui/banner"
)

func fill(img *image.Gray, rect image.Rectangle, value uint8) {
	for y := rect.Min.Y; y < rect.Max.Y; y++ {
		for x := rect.Min.X; x < rect.Max.X; x++ {
			img.SetGray(x, y, color.Gray{Y: value})
		}
	}
}

func TestABrightObjectCellBecomesAFullBrailleCellInTheForegroundClass(t *testing.T) {
	const rows, cols = 10, 40
	scene := image.NewGray(image.Rect(0, 0, cols*2, rows*4))
	mask := image.NewGray(image.Rect(0, 0, cols*2, rows*4))
	cell := image.Rect(2, 4, 4, 8)
	fill(scene, cell, 255)
	fill(mask, cell, 255)

	f := convertFrame(scene, mask, rows, cols, gains{object: objectGain, background: backgroundGain})

	at := 1*cols + 1
	if f.Kinds[at] != banner.KindBraille || f.Codes[at] != 0xff {
		t.Fatalf("cell kind %d code %#x, want foreground braille 0xff", f.Kinds[at], f.Codes[at])
	}
	for i, kind := range f.Kinds {
		if i != at && kind == banner.KindBraille {
			t.Fatalf("cell %d is foreground, only %d should be", i, at)
		}
	}
}

func dots(scene, mask *image.Gray, level uint8, rows, cols int) int {
	fill(scene, scene.Bounds(), level)
	f := convertFrame(scene, mask, rows, cols, gains{object: objectGain, background: backgroundGain})
	total := 0
	for _, code := range f.Codes {
		total += bits.OnesCount8(code)
	}

	return total
}

func TestBackgroundTextureGetsDenserWithTheSceneBrightnessAndStaysDim(t *testing.T) {
	const rows, cols = 10, 40
	scene := image.NewGray(image.Rect(0, 0, cols*2, rows*4))
	mask := image.NewGray(image.Rect(0, 0, cols*2, rows*4))

	black, dark, mid, bright := dots(scene, mask, 0, rows, cols), dots(scene, mask, 40, rows, cols), dots(scene, mask, 100, rows, cols), dots(scene, mask, 255, rows, cols)

	if black != 0 || dark <= black || mid <= dark || bright <= mid {
		t.Fatalf("dot counts black %d dark %d mid %d bright %d are not increasing from zero", black, dark, mid, bright)
	}
	f := convertFrame(scene, mask, rows, cols, gains{object: objectGain, background: backgroundGain})
	for cell, kind := range f.Kinds {
		if kind != banner.KindBraille|banner.KindDim {
			t.Fatalf("bright background cell %d has kind %d, want dim braille", cell, kind)
		}
	}
}

func TestBackgroundDotsAreNotAFixedPatternSoGlyphsVary(t *testing.T) {
	const rows, cols = 10, 40
	scene := image.NewGray(image.Rect(0, 0, cols*2, rows*4))
	mask := image.NewGray(image.Rect(0, 0, cols*2, rows*4))
	fill(scene, scene.Bounds(), 60)

	f := convertFrame(scene, mask, rows, cols, gains{object: objectGain, background: backgroundGain})

	distinct := map[byte]bool{}
	for _, code := range f.Codes {
		distinct[code] = true
	}
	if len(distinct) < 8 {
		t.Fatalf("only %d distinct glyphs on a flat scene", len(distinct))
	}
}
