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

func TestABrightBackgroundCellIsDimAndEvenADarkOneKeepsASingleDotOfTexture(t *testing.T) {
	const rows, cols = 10, 40
	scene := image.NewGray(image.Rect(0, 0, cols*2, rows*4))
	mask := image.NewGray(image.Rect(0, 0, cols*2, rows*4))
	fill(scene, image.Rect(2, 4, 4, 8), 255)

	f := convertFrame(scene, mask, rows, cols, gains{object: objectGain, background: backgroundGain})

	if got := f.Kinds[1*cols+1]; got != banner.KindBraille|banner.KindDim {
		t.Fatalf("bright background kind %d, want dim braille", got)
	}
	if kind, code := f.Kinds[0], f.Codes[0]; kind != banner.KindBraille|banner.KindDim || bits.OnesCount8(code) != 1 {
		t.Fatalf("dark cell kind %d code %#x, want one dim dot", kind, code)
	}
}

func TestAPitchBlackSceneStillFillsEveryCell(t *testing.T) {
	const rows, cols = 10, 40
	scene := image.NewGray(image.Rect(0, 0, cols*2, rows*4))
	mask := image.NewGray(image.Rect(0, 0, cols*2, rows*4))

	f := convertFrame(scene, mask, rows, cols, gains{object: objectGain, background: backgroundGain})

	for cell, kind := range f.Kinds {
		if kind == 0 {
			t.Fatalf("cell %d is empty", cell)
		}
	}
}
