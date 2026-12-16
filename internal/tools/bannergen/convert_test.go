package main

import (
	"image"
	"image/color"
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
		if i != at && kind != 0 {
			t.Fatalf("cell %d is drawn, only %d should be", i, at)
		}
	}
}

func TestABrightBackgroundCellIsDimAndADarkOneIsEmpty(t *testing.T) {
	const rows, cols = 10, 40
	scene := image.NewGray(image.Rect(0, 0, cols*2, rows*4))
	mask := image.NewGray(image.Rect(0, 0, cols*2, rows*4))
	fill(scene, image.Rect(2, 4, 4, 8), 255)

	f := convertFrame(scene, mask, rows, cols, gains{object: objectGain, background: backgroundGain})

	if got := f.Kinds[1*cols+1]; got != banner.KindBraille|banner.KindDim {
		t.Fatalf("bright background kind %d, want dim braille", got)
	}
	if got := f.Kinds[0]; got != 0 {
		t.Fatalf("dark cell kind %d, want empty", got)
	}
}

func TestNothingIsDrawnInsideTheTextBox(t *testing.T) {
	const rows, cols = 10, 40
	scene := image.NewGray(image.Rect(0, 0, cols*2, rows*4))
	mask := image.NewGray(image.Rect(0, 0, cols*2, rows*4))
	fill(scene, scene.Bounds(), 255)
	fill(mask, mask.Bounds(), 255)

	f := convertFrame(scene, mask, rows, cols, gains{object: objectGain, background: backgroundGain})

	box := banner.Text(rows, cols)
	for cell, kind := range f.Kinds {
		if row, col := cell/cols, cell%cols; kind == 0 != box.Blank(row, col) {
			t.Fatalf("row %d col %d: kind %d, text box blank is %v", row, col, kind, box.Blank(row, col))
		}
	}
}
