package ui

type Tone int

const (
	Accent Tone = iota
	Success
	Warning
	Error
	Gray
	Dim
)

var codes = [...]string{Accent: "36", Success: "32", Warning: "33", Error: "31", Gray: "90", Dim: "2"}

func (t Tone) Paint(text string, colors bool) string {
	if !colors || text == "" {
		return text
	}

	return "\x1b[" + codes[t] + "m" + text + "\x1b[0m"
}

func Bold(text string, colors bool) string {
	if !colors || text == "" {
		return text
	}

	return "\x1b[1m" + text + "\x1b[0m"
}

func Struck(text string, colors bool) string {
	if !colors || text == "" {
		return text
	}

	return "\x1b[2;9m" + text + "\x1b[0m"
}
