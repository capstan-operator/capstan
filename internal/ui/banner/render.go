package banner

import (
	"fmt"
	"strings"
)

const rail = "\x1b[90m│\x1b[0m  "

func (p *player) frame(index int, redraw bool) string {
	var b strings.Builder
	if redraw {
		fmt.Fprintf(&b, "\x1b[%dA", p.drawing.Rows)
	}
	for _, row := range Rows(p.drawing, index, p.version) {
		b.WriteString(row)
		b.WriteByte('\n')
	}

	return b.String()
}

func Rows(d Drawing, index int, version string) []string {
	kinds := append([]byte{}, d.Frames[index].Kinds...)
	codes := append([]byte{}, d.Frames[index].Codes...)
	stamp(d, kinds, codes, version)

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

func stamp(d Drawing, kinds, codes []byte, version string) {
	box := Text(d.Rows, d.Cols)
	put := func(row int, text string, dim bool, col int) int {
		for _, r := range text {
			if r < 0x20 || r > 0x7e || col >= d.Cols {
				continue
			}
			cell := row*d.Cols + col
			kinds[cell], codes[cell] = 0, byte(r)
			if dim {
				kinds[cell] = KindDim
			}
			col++
		}

		return col
	}
	col := put(box.Row, Name, false, box.Col)
	col = put(box.Row, " ", false, col)
	put(box.Row, version, true, col)
	put(box.Row+1, Tagline, true, box.Col)
}
