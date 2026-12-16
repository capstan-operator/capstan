package banner

import (
	"slices"
	"strings"
	"testing"

	"github.com/gkampitakis/go-snaps/snaps"
)

func TestTheEmbeddedBannerDecodesToEightyEightValidFramesAtEverySize(t *testing.T) {
	drawings, err := Decode(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(drawings) < 3 {
		t.Fatalf("%d sizes, want at least 3", len(drawings))
	}
	for _, d := range drawings {
		if len(d.Frames) != 88 {
			t.Errorf("%dx%d has %d frames, want 88", d.Cols, d.Rows, len(d.Frames))
		}
		if err := d.Validate(); err != nil {
			t.Errorf("%dx%d: %v", d.Cols, d.Rows, err)
		}
	}
	if !slices.IsSortedFunc(drawings, func(a, b Drawing) int { return a.Cols - b.Cols }) {
		t.Error("sizes are not in ascending width order")
	}
}

func TestEverySizeMovesAndEndsOnAStillWithBothClassesOfCells(t *testing.T) {
	drawings, _ := Decode(data)
	for _, d := range drawings {
		first, last := d.Frames[0], d.Frames[len(d.Frames)-1]
		if slices.Equal(first.Codes, last.Codes) {
			t.Errorf("%dx%d: first and last frame are the same", d.Cols, d.Rows)
		}
		var object, background int
		for _, kind := range last.Kinds {
			switch kind {
			case KindBraille:
				object++
			case KindBraille | KindDim:
				background++
			}
		}
		if object == 0 || background == 0 {
			t.Errorf("%dx%d last frame has %d object and %d background cells", d.Cols, d.Rows, object, background)
		}
	}
}

func TestTheTextBoxIsLeftEmptyInTheArtSoTheNameAndTaglineFit(t *testing.T) {
	drawings, _ := Decode(data)
	for _, d := range drawings {
		box := Text(d.Rows, d.Cols)
		if box.Width < len(Name)+1+len("0.0.0") || box.Width < len(Tagline) {
			t.Errorf("%dx%d: text box is %d wide", d.Cols, d.Rows, box.Width)
		}
		for i, f := range d.Frames {
			for cell, kind := range f.Kinds {
				if row, col := cell/d.Cols, cell%d.Cols; kind != 0 && box.Blank(row, col) {
					t.Fatalf("%dx%d frame %d: art drawn at row %d col %d inside the text box", d.Cols, d.Rows, i, row, col)
				}
			}
		}
	}
}

func TestEncodingThenDecodingGivesTheSameDrawing(t *testing.T) {
	d := Drawing{Rows: 2, Cols: 3, Frames: []Frame{
		{Kinds: []byte{0, 2, 3, 2, 2, 0}, Codes: []byte{0, 0xff, 0x01, 0x80, 0x24, 0}},
		{Kinds: []byte{0, 2, 3, 3, 2, 2}, Codes: []byte{0, 0xf0, 0x01, 0x81, 0x24, 0x02}},
	}}

	packed, err := Encode([]Drawing{d})
	if err != nil {
		t.Fatal(err)
	}
	got, err := Decode(packed)
	if err != nil {
		t.Fatal(err)
	}

	if len(got) != 1 || got[0].Rows != 2 || got[0].Cols != 3 || len(got[0].Frames) != 2 {
		t.Fatalf("decoded %+v", got)
	}
	for i, want := range d.Frames {
		if !slices.Equal(got[0].Frames[i].Kinds, want.Kinds) || !slices.Equal(got[0].Frames[i].Codes, want.Codes) {
			t.Errorf("frame %d differs: %+v, want %+v", i, got[0].Frames[i], want)
		}
	}
}

func TestACellWithAnUnknownKindIsRefused(t *testing.T) {
	d := Drawing{Rows: 1, Cols: 1, Frames: []Frame{{Kinds: []byte{4}, Codes: []byte{1}}}}

	if _, err := Encode([]Drawing{d}); err == nil {
		t.Fatal("encoded a cell of kind 4")
	}
}

func TestTheLastFrameAtFiftySixColumnsWithTheNameAndVersion(t *testing.T) {
	drawings, _ := Decode(data)
	d := drawings[1]

	rows := Rows(d, len(d.Frames)-1, "1.2.3")

	snaps.MatchSnapshot(t, strings.Join(rows, "\n"))
}
