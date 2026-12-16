package banner

import (
	"math/bits"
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

func TestNoSingleGlyphCoversMoreThanAQuarterOfTheDrawnBackgroundInTheLastFrame(t *testing.T) {
	drawings, _ := Decode(data)
	for _, d := range drawings {
		last := d.Frames[len(d.Frames)-1]
		counts := map[byte]int{}
		background := 0
		for cell, kind := range last.Kinds {
			if kind != KindBraille|KindDim {
				continue
			}
			counts[last.Codes[cell]]++
			background++
		}
		for code, n := range counts {
			if n*4 > background {
				t.Errorf("%dx%d: glyph %q covers %d of %d background cells", d.Cols, d.Rows, rune(0x2800+int(code)), n, background)
			}
		}
	}
}

func TestTheBackgroundMovesAtLeastAThirdBetweenTheFirstAndLastFrame(t *testing.T) {
	drawings, _ := Decode(data)
	for _, d := range drawings {
		first, last := d.Frames[0], d.Frames[len(d.Frames)-1]
		changed, background := 0, 0
		for cell := range last.Kinds {
			if last.Kinds[cell] != KindBraille|KindDim && first.Kinds[cell] != KindBraille|KindDim {
				continue
			}
			background++
			if first.Codes[cell] != last.Codes[cell] || first.Kinds[cell] != last.Kinds[cell] {
				changed++
			}
		}
		if changed*10 < background*3 {
			t.Errorf("%dx%d: only %d of %d background cells differ", d.Cols, d.Rows, changed, background)
		}
	}
}

func TestEverySizeShowsAtLeastTheVersionLineAndTheLargestEveryTagline(t *testing.T) {
	drawings, _ := Decode(data)
	for _, d := range drawings {
		rows := strings.Join(Rows(d, len(d.Frames)-1, nil, "0.12.3-rc1"), "\n")
		if !strings.Contains(terminalText(rows), "Capstan 0.12.3-rc1") {
			t.Errorf("%dx%d does not show the version line with a long version", d.Cols, d.Rows)
		}
		for _, lines := range Taglines {
			fits := d.Fits(lines)
			if d.Cols == drawings[len(drawings)-1].Cols && !fits {
				t.Errorf("%dx%d cannot show %v", d.Cols, d.Rows, lines)
			}
			shown := strings.Contains(strings.Join(Rows(d, len(d.Frames)-1, lines, "1.0.0"), "\n"), lines[0])
			if shown != fits {
				t.Errorf("%dx%d tagline %v: Fits is %v but shown is %v", d.Cols, d.Rows, lines, fits, shown)
			}
		}
	}
}

func terminalText(rows string) string {
	return strings.NewReplacer("\x1b[2m", "", "\x1b[0m", "", "\x1b[K", "", "\x1b[90m", "").Replace(rows)
}

func TestTheLargestSizeIsNoBiggerThanLaravelsBannerAndNoRowIsBlank(t *testing.T) {
	drawings, _ := Decode(data)
	largest := drawings[len(drawings)-1]
	if largest.Cols > 66 || largest.Rows > 16 {
		t.Errorf("largest is %dx%d, want at most 66x16", largest.Cols, largest.Rows)
	}
	for _, d := range drawings {
		for row := range d.Rows {
			for i, f := range d.Frames {
				if !slices.ContainsFunc(f.Kinds[row*d.Cols:(row+1)*d.Cols], func(k byte) bool { return k != 0 }) {
					t.Fatalf("%dx%d frame %d: row %d is blank", d.Cols, d.Rows, i, row)
				}
			}
		}
	}
}

func TestTheVersionLineAndTheTaglineNeverShareARow(t *testing.T) {
	drawings, _ := Decode(data)
	for _, d := range drawings {
		if d.Tagline.Row+TaglineRows > d.Version.Row {
			t.Errorf("%dx%d: tagline rows %d-%d reach the version row %d", d.Cols, d.Rows, d.Tagline.Row, d.Tagline.Row+TaglineRows-1, d.Version.Row)
		}
	}
}

func TestTheTaglineWordsAreAirPaddedAndTheRestOfTheArtIsKept(t *testing.T) {
	d := Drawing{Rows: 4, Cols: 30, Tagline: Anchor{Row: 0, Col: 10}, Version: Anchor{Row: 3, Col: 11}}
	d.Frames = stillFrames(40, 120)

	rows := Rows(d, 39, []string{"AB", "CDEF"}, "1")

	if want := "\x1b[90m│\x1b[0m  " + strings.Repeat("⣿", 9) + " \x1b[2mAB\x1b[0m " + strings.Repeat("⣿", 17) + "\x1b[K"; rows[0] != want {
		t.Errorf("row 0 = %q, want %q", rows[0], want)
	}
	if !strings.Contains(rows[1], strings.Repeat("⣿", 9)+" CDEF "+strings.Repeat("⣿", 15)) {
		t.Errorf("row 1 = %q: one cell of air must surround the word", rows[1])
	}
	if strings.Contains(strings.TrimPrefix(rows[2], "\x1b[90m│\x1b[0m  "), " ") {
		t.Errorf("row 2 has no word and must stay full art: %q", rows[2])
	}
}

func stillFrames(count, cells int) []Frame {
	frames := make([]Frame, count)
	for i := range frames {
		frames[i] = Frame{Kinds: repeatByte(cells, KindBraille), Codes: repeatByte(cells, 0xff)}
	}

	return frames
}

func repeatByte(n int, value byte) []byte {
	out := make([]byte, n)
	for i := range out {
		out[i] = value
	}

	return out
}

func TestEncodingThenDecodingGivesTheSameDrawing(t *testing.T) {
	d := Drawing{Rows: 2, Cols: 3, Tagline: Anchor{Row: 1, Col: 2}, Version: Anchor{Row: 0, Col: 1}, Frames: []Frame{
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

	if len(got) != 1 || got[0].Rows != 2 || got[0].Cols != 3 || got[0].Tagline != d.Tagline || got[0].Version != d.Version || len(got[0].Frames) != 2 {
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

func TestTheLastFrameAtSixtyFourColumnsWithATaglineAndTheVersion(t *testing.T) {
	drawings, _ := Decode(data)
	d := drawings[len(drawings)-1]

	rows := Rows(d, len(d.Frames)-1, Taglines[0], "1.2.3")

	snaps.MatchSnapshot(t, strings.Join(rows, "\n"))
}

func TestATaglineThatRunsPastTheRightEdgeIsLeftOutAndOnlyTheVersionLineShows(t *testing.T) {
	d := Drawing{Rows: 4, Cols: 30, Tagline: Anchor{Row: 0, Col: 24}, Version: Anchor{Row: 3, Col: 11}}
	d.Frames = stillFrames(40, 120)

	rows := strings.Join(Rows(d, 39, []string{"SELF-HEALING"}, "1.0"), "\n")

	if strings.Contains(rows, "SELF") || !strings.Contains(terminalText(rows), "Capstan 1.0") {
		t.Errorf("rows = %q", rows)
	}
}

func TestAStandardEightyByTwentyFourTerminalGetsTheLargestDrawing(t *testing.T) {
	drawings, _ := Decode(data)

	got, ok := Choose(drawings, 80, 24)

	if !ok || got.Cols != 64 || got.Rows != 16 {
		t.Fatalf("Choose(80x24) = %dx%d, %v; want 64x16", got.Cols, got.Rows, ok)
	}
}

const scrambleSet = "+-:~;=·*"

func plain(rows []string) string {
	return terminalText(strings.Join(rows, "\n"))
}

func TestNoTextShowsAtTheFirstFrameAndEverythingIsTypedByTheLast(t *testing.T) {
	drawings, _ := Decode(data)
	d := drawings[len(drawings)-1]

	if first := plain(Rows(d, 0, Taglines[0], "1.2.3")); strings.ContainsAny(first, "BUILDCapstan") {
		t.Errorf("text at frame 0: %q", first)
	}
	last := plain(Rows(d, len(d.Frames)-1, Taglines[0], "1.2.3"))
	for _, want := range []string{"BUILD", "SELF-HEALING", "SYSTEMS", "Capstan 1.2.3"} {
		if !strings.Contains(last, want) {
			t.Errorf("last frame lacks %q", want)
		}
	}
}

func TestEachLineTypesOneLetterPerFrameWithScrambleCellsAheadOfIt(t *testing.T) {
	d := Drawing{Rows: 4, Cols: 40, Tagline: Anchor{Row: 0, Col: 10}, Version: Anchor{Row: 3, Col: 20}}
	d.Frames = stillFrames(88, 160)
	line := func(frame, r int) string {
		return strings.Split(plain(Rows(d, frame, []string{"BUILD"}, "1")), "\n")[r]
	}
	if got := line(5, 0); strings.Contains(got, "B") || strings.ContainsAny(got, scrambleSet) {
		t.Errorf("frame 5 already shows text: %q", got)
	}
	if got := line(6, 0); !strings.Contains(got, " B") {
		t.Errorf("frame 6 = %q, want the first letter", got)
	}
	if got := line(8, 0); !strings.Contains(got, " BUI") || strings.Contains(got, "BUIL") {
		t.Errorf("frame 8 = %q, want exactly three letters", got)
	}
	if line(8, 0) == line(9, 0) {
		t.Error("the same frame twice")
	}
}

func TestAFullyTypedLineNeverShowsAScrambleGlyphAgain(t *testing.T) {
	drawings, _ := Decode(data)
	d := drawings[len(drawings)-1]
	for frame := 34; frame < len(d.Frames); frame++ {
		text := plain(Rows(d, frame, Taglines[2], "0.1.0"))
		for row := range strings.SplitSeq(text, "\n") {
			if strings.ContainsAny(strings.Map(func(r rune) rune {
				if r >= 0x2800 && r <= 0x28ff {
					return -1
				}
				return r
			}, row), scrambleSet) {
				t.Fatalf("frame %d still scrambles: %q", frame, row)
			}
		}
	}
}

func TestOnlyTheVisibleTextAndOneAirCellAroundItReplaceTheTexture(t *testing.T) {
	drawings, _ := Decode(data)
	d := drawings[len(drawings)-1]
	for _, frame := range []int{8, 12, 20, 30, 60} {
		kinds := append([]byte{}, d.Frames[frame].Kinds...)
		codes := append([]byte{}, d.Frames[frame].Codes...)
		stamp(d, frame, kinds, codes, Taglines[0], "0.1.0")

		reach := map[int][2]int{}
		for _, l := range lines(d, Taglines[0], "0.1.0") {
			typed, scramble := l.cells(frame)
			if typed > 0 {
				reach[l.row] = [2]int{l.col - 1, l.col + typed + scramble}
			}
		}
		for cell := range kinds {
			row, col := cell/d.Cols, cell%d.Cols
			if span, ok := reach[row]; ok && col >= span[0] && col <= span[1] {
				continue
			}
			if kinds[cell] != d.Frames[frame].Kinds[cell] || codes[cell] != d.Frames[frame].Codes[cell] {
				t.Fatalf("frame %d row %d col %d changed outside the text and its air", frame, row, col)
			}
		}
	}
}

func TestTheScrambleChangesFromFrameToFrame(t *testing.T) {
	seen := map[byte]bool{}
	for frame := range 40 {
		seen[glyph(frame, 7)] = true
	}
	if len(seen) < 4 {
		t.Errorf("only %d distinct glyphs across 40 frames", len(seen))
	}
}

func dotCount(code byte) int { return bits.OnesCount8(code) }

func TestTheObjectIsAtLeastThreeTimesDenserThanTheBackgroundInTheLastFrame(t *testing.T) {
	drawings, _ := Decode(data)
	for _, d := range drawings {
		last := d.Frames[len(d.Frames)-1]
		var objectDots, objectCells, backgroundDots, backgroundCells int
		for cell, kind := range last.Kinds {
			switch kind {
			case KindBraille:
				objectDots += dotCount(last.Codes[cell])
				objectCells++
			case KindBraille | KindDim:
				backgroundDots += dotCount(last.Codes[cell])
				backgroundCells++
			}
		}
		if objectCells == 0 || backgroundCells == 0 {
			t.Fatalf("%dx%d: %d object and %d background cells", d.Cols, d.Rows, objectCells, backgroundCells)
		}
		if float64(objectDots)/float64(objectCells) < 3*float64(backgroundDots)/float64(backgroundCells) {
			t.Errorf("%dx%d: %d dots over %d object cells against %d over %d background cells", d.Cols, d.Rows, objectDots, objectCells, backgroundDots, backgroundCells)
		}
	}
}

func nextToObject(d Drawing, f Frame, cell int) bool {
	row, col := cell/d.Cols, cell%d.Cols
	for r := max(row-1, 0); r <= min(row+1, d.Rows-1); r++ {
		for c := max(col-1, 0); c <= min(col+1, d.Cols-1); c++ {
			if f.Kinds[r*d.Cols+c] == KindBraille {
				return true
			}
		}
	}

	return false
}

func TestTheCellsAroundTheObjectAreMostlyBlank(t *testing.T) {
	drawings, _ := Decode(data)
	for _, d := range drawings {
		last := d.Frames[len(d.Frames)-1]
		halo, blank := 0, 0
		for cell, kind := range last.Kinds {
			if kind == KindBraille || !nextToObject(d, last, cell) {
				continue
			}
			halo++
			if kind == 0 {
				blank++
			}
		}
		if halo == 0 || blank*10 < halo*8 {
			t.Errorf("%dx%d: only %d of %d cells next to the object are blank", d.Cols, d.Rows, blank, halo)
		}
	}
}
