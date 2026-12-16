package banner

import (
	"fmt"
	"strings"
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
	stamp(d, kinds, codes, tagline, version)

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
			b.WriteByte(codes[i])
		}
	}
	if dim {
		b.WriteString("\x1b[0m")
	}
	b.WriteString("\x1b[K")

	return b.String()
}

func printable(text string, limit int) string {
	var b strings.Builder
	for _, r := range text {
		if r >= 0x20 && r <= 0x7e && b.Len() < limit {
			b.WriteRune(r)
		}
	}

	return b.String()
}

type textCells struct {
	d     Drawing
	kinds []byte
	codes []byte
}

func (t textCells) put(row, col int, text string, dim bool) {
	for i := range len(text) + 2 {
		cell := row*t.d.Cols + col - 1 + i
		t.kinds[cell], t.codes[cell] = 0, 0
	}
	for i := range len(text) {
		cell := row*t.d.Cols + col + i
		t.codes[cell] = text[i]
		if dim {
			t.kinds[cell] = KindDim
		}
	}
}

func stamp(d Drawing, kinds, codes []byte, tagline []string, version string) {
	t := textCells{d: d, kinds: kinds, codes: codes}
	if d.Fits(tagline) {
		for i, line := range tagline {
			t.put(d.Tagline.Row+i, d.Tagline.Col, line, false)
		}
	}
	text := Name
	version = printable(version, VersionWidth-len(Name)-1)
	if version != "" {
		text += " " + version
	}
	t.put(d.Version.Row, d.Version.Col, text, false)
	for i := range len(version) {
		t.kinds[d.Version.Row*d.Cols+d.Version.Col+len(Name)+1+i] = KindDim
	}
}
