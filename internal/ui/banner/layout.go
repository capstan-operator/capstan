package banner

const (
	textRows    = 2
	textMargin  = 1
	textColumn  = 56
	textPercent = 100
)

type TextBox struct {
	Row   int
	Col   int
	Width int
}

func Text(rows, cols int) TextBox {
	col := cols * textColumn / textPercent

	return TextBox{Row: rows/2 - textRows/2, Col: col, Width: cols - col}
}

func (t TextBox) Blank(row, col int) bool {
	return col >= t.Col && row >= t.Row-textMargin && row < t.Row+textRows+textMargin
}
