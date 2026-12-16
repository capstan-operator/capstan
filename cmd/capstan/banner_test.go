package main

import (
	"bytes"
	"testing"

	"github.com/capstan-operator/capstan/internal/terminal"
	"github.com/capstan-operator/capstan/internal/ui"
)

func TestTheBannerShowsOnlyInAWideEnoughTerminalWithoutAnOptOut(t *testing.T) {
	wide := bannerWidth()
	cases := []struct {
		name  string
		env   map[string]string
		tty   bool
		width int
		want  bool
	}{
		{"a terminal wide enough shows it", nil, true, wide, true},
		{"a pipe or file hides it", nil, false, 120, false},
		{"a terminal one column too narrow hides it", nil, true, wide - 1, false},
		{"an unknown width hides it", nil, true, 0, false},
		{"CI hides it", map[string]string{"CI": "true"}, true, 120, false},
		{"TERM=dumb hides it", map[string]string{"TERM": "dumb"}, true, 120, false},
		{"NO_COLOR hides it", map[string]string{"NO_COLOR": "1"}, true, 120, false},
		{"an empty NO_COLOR does not hide it", map[string]string{"NO_COLOR": ""}, true, 120, true},
		{"CAPSTAN_NO_BANNER with any value hides it", map[string]string{"CAPSTAN_NO_BANNER": "0"}, true, 120, false},
		{"an empty CAPSTAN_NO_BANNER does not hide it", map[string]string{"CAPSTAN_NO_BANNER": ""}, true, 120, true},
		{"TERM=xterm does not hide it", map[string]string{"TERM": "xterm-256color"}, true, 120, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := showBanner(func(key string) string { return tc.env[key] }, tc.tty, tc.width)
			if got != tc.want {
				t.Errorf("showBanner = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestTheBannerShowsTheWordmarkAndTheVersion(t *testing.T) {
	matchSnapshot(t, renderBanner("v1.2.3", terminal.Plain)+"\n")
}

func TestTheBannerPaintsTheWordmarkInTheAccentColorWhenTheTerminalShowsColors(t *testing.T) {
	got := renderBanner("v1.2.3", terminal.ANSI)

	if terminal.StripEscapes(got) != renderBanner("v1.2.3", terminal.Plain) || got == renderBanner("v1.2.3", terminal.Plain) {
		t.Fatalf("got %q", got)
	}
}

func TestTheBannerIsDrawnOnTheRailAfterTheCap(t *testing.T) {
	t.Setenv("TERM", "xterm-256color")
	t.Setenv("NO_COLOR", "")
	t.Setenv("CI", "")
	t.Setenv(skipBannerEnv, "")
	var out bytes.Buffer
	r := ui.NewRail(&out, 100)

	playBanner(r, "v1.2.3")

	matchSnapshot(t, terminal.StripEscapes(out.String()))
}

func TestNoBannerIsDrawnOnARailThatIsTooNarrowForIt(t *testing.T) {
	t.Setenv("TERM", "xterm-256color")
	t.Setenv("NO_COLOR", "")
	t.Setenv("CI", "")
	t.Setenv(skipBannerEnv, "")
	var out bytes.Buffer

	playBanner(ui.NewRail(&out, bannerWidth()-1), "v1.2.3")

	if out.Len() != 0 {
		t.Errorf("got %q", out.String())
	}
}
