package main

import (
	"testing"

	"github.com/capstan-operator/capstan/internal/ui/banner"
)

func grid(rows, cols int, objectCols int) []bool {
	taken := make([]bool, rows*cols)
	for row := range rows - 2 {
		for col := range objectCols {
			taken[row*cols+col] = true
		}
	}

	return taken
}

func TestTheTaglineSitsRightOfTheObjectAndTheVersionOnTheLowestFreeRow(t *testing.T) {
	const rows, cols = 20, 80
	taken := grid(rows, cols, 40)

	tagline, version, err := placeText(taken, rows, cols)
	if err != nil {
		t.Fatal(err)
	}

	if tagline.Col < 40 || tagline.Col != cols*taglinePercent/100 {
		t.Errorf("tagline column %d, want 44 right of the object", tagline.Col)
	}
	if version.Row != rows-1 || version.Col != cols-banner.VersionWidth-1 {
		t.Errorf("version at %+v, want the last row at the right edge", version)
	}
	if tagline.Row+banner.TaglineRows > version.Row {
		t.Errorf("tagline %+v reaches the version row %d", tagline, version.Row)
	}
}

func TestTheTaglineNeverTouchesAnObjectCellOrItsAir(t *testing.T) {
	const rows, cols = 20, 80
	taken := grid(rows, cols, 60)

	tagline, _, err := placeText(taken, rows, cols)
	if err != nil {
		t.Fatal(err)
	}

	for row := tagline.Row; row < tagline.Row+banner.TaglineRows; row++ {
		if taken[row*cols+tagline.Col-1] {
			t.Fatalf("air cell left of the tagline at row %d is on the object", row)
		}
	}
	if tagline.Col < 61 {
		t.Errorf("tagline column %d overlaps an object that ends at column 59", tagline.Col)
	}
}

func TestADrawingWithNoRoomForTheVersionLineFailsTheGenerator(t *testing.T) {
	taken := make([]bool, 10*30)
	for i := range taken {
		taken[i] = true
	}

	if _, _, err := placeText(taken, 10, 30); err == nil {
		t.Fatal("placeText accepted a fully covered drawing")
	}
}
