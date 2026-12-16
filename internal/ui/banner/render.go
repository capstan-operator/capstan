package banner

import (
	"fmt"
	"strings"

	"golang.org/x/mod/module"
)

const (
	rail      = "\x1b[90m│\x1b[0m  "
	syncStart = "\x1b[?2026h"
	syncEnd   = "\x1b[?2026l"
)

func (p *player) frame(index int) string {
	rows := Rows(p.drawing, index, p.tagline, p.version)
	var b strings.Builder
	b.WriteString(syncStart)
	switch {
	case p.top > 0:
		b.WriteString("\x1b7")
		for i, row := range rows {
			fmt.Fprintf(&b, "\x1b[%d;1H%s", p.top+i, row)
		}
		b.WriteString("\x1b8")
	default:
		fmt.Fprintf(&b, "\x1b[%dA", p.drawing.Rows)
		for _, row := range rows {
			b.WriteString(row + "\n")
		}
	}
	b.WriteString(syncEnd)

	return b.String()
}

func (p *player) firstFrame() string {
	var b strings.Builder
	for _, row := range Rows(p.drawing, 0, p.tagline, p.version) {
		b.WriteString(row + "\n")
	}

	return b.String()
}

func Rows(d Drawing, index int, tagline []string, version string) []string {
	kinds := append([]byte{}, d.Frames[index].Kinds...)
	codes := append([]byte{}, d.Frames[index].Codes...)
	stamp(d, index, kinds, codes, tagline, version)

	rows := make([]string, d.Rows)
	for row := range d.Rows {
		rows[row] = renderRow(kinds[row*d.Cols:(row+1)*d.Cols], codes[row*d.Cols:(row+1)*d.Cols])
	}

	return rows
}

func renderRow(kinds, codes []byte) string {
	end := len(kinds)
	for end > 0 && kinds[end-1] == 0 && codes[end-1] == 0 {
		end--
	}
	var b strings.Builder
	b.WriteString(rail)
	dim := false
	for i := range end {
		wantDim := kinds[i]&KindDim != 0
		if wantDim != dim {
			if wantDim {
				b.WriteString("\x1b[2m")
			} else {
				b.WriteString("\x1b[0m")
			}
			dim = wantDim
		}
		switch {
		case kinds[i]&KindBraille != 0:
			b.WriteRune(0x2800 + rune(codes[i]))
		case codes[i] == 0:
			b.WriteByte(' ')
		default:
			b.WriteRune(rune(codes[i]))
		}
	}
	if dim {
		b.WriteString("\x1b[0m")
	}
	b.WriteString("\x1b[K")

	return b.String()
}

const (
	firstLineFrame = 6
	lineGap        = 4
	scrambleReach  = 3
	scrambleGlyphs = "+-:~;=\xb7*"
)

func printable(text string, limit int) string {
	var b strings.Builder
	for _, r := range text {
		if r >= 0x20 && r <= 0x7e && b.Len() < limit {
			b.WriteRune(r)
		}
	}

	return b.String()
}

type textLine struct {
	row     int
	col     int
	text    string
	start   int
	dimFrom int
}

func (l textLine) typed(frame int) int {
	return min(max(frame-l.start+1, 0), len(l.text))
}

func (l textLine) cells(frame int) (typed, scramble int) {
	typed = l.typed(frame)
	if typed > 0 && typed < len(l.text) {
		scramble = min(scrambleReach, len(l.text)-typed)
	}

	return typed, scramble
}

func glyph(frame, cell int) byte {
	h := uint32(frame)*2654435761 ^ uint32(cell)*40503
	h ^= h >> 15

	return scrambleGlyphs[int(h)%len(scrambleGlyphs)]
}

func (l textLine) put(d Drawing, frame int, kinds, codes []byte) {
	typed, scramble := l.cells(frame)
	if typed == 0 {
		return
	}
	for i := -1; i <= typed+scramble; i++ {
		cell := l.row*d.Cols + l.col + i
		kinds[cell], codes[cell] = 0, 0
	}
	for i := range typed + scramble {
		cell := l.row*d.Cols + l.col + i
		if i < typed {
			codes[cell] = l.text[i]
		} else {
			codes[cell] = glyph(frame, cell)
		}
		if i >= l.dimFrom {
			kinds[cell] = KindDim
		}
	}
}

func lines(d Drawing, tagline []string, version string) []textLine {
	var out []textLine
	start := firstLineFrame
	if d.Fits(tagline) {
		for i, word := range tagline {
			dimFrom := len(word)
			if i == 0 {
				dimFrom = 0
			}
			out = append(out, textLine{row: d.Tagline.Row + i, col: d.Tagline.Col, text: word, start: start, dimFrom: dimFrom})
			start += lineGap
		}
	}
	text := Name
	version = printable(devVersion(version), d.Cols-2-len(Name)-1)
	if version != "" {
		text += " " + version
	}
	col := min(d.Version.Col, d.Cols-len(text)-1)

	return append(out, textLine{row: d.Version.Row, col: col, text: text, start: start, dimFrom: len(Name) + 1})
}

func stamp(d Drawing, frame int, kinds, codes []byte, tagline []string, version string) {
	for _, line := range lines(d, tagline, version) {
		line.put(d, frame, kinds, codes)
	}
}

func devVersion(version string) string {
	if !module.IsPseudoVersion(version) {
		return version
	}
	base, _, _ := strings.Cut(version, "-")

	return base + "-dev"
}
