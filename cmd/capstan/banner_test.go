package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/capstan-operator/capstan/internal/terminal"
	"github.com/capstan-operator/capstan/internal/ui"
)

func TestTheBannerShowsTheWordmarkAndTheVersion(t *testing.T) {
	matchSnapshot(t, renderBanner("v1.2.3", terminal.Plain)+"\n")
}

func TestTheBannerPaintsTheWordmarkInTheAccentColorWhenTheTerminalShowsColors(t *testing.T) {
	got := renderBanner("v1.2.3", terminal.ANSI)

	if terminal.StripEscapes(got) != renderBanner("v1.2.3", terminal.Plain) || got == renderBanner("v1.2.3", terminal.Plain) {
		t.Fatalf("got %q", got)
	}
}

func TestWhenTheAnimationIsOffTheStaticWordmarkIsDrawnOnTheRailAfterTheCap(t *testing.T) {
	t.Setenv(skipBannerEnv, "")
	var out bytes.Buffer
	r := ui.NewRail(&out, 100)

	playBanner(r, "v1.2.3")
	r.Info("next")

	matchSnapshot(t, terminal.StripEscapes(out.String()))
}

func TestNoBannerIsDrawnOnARailThatIsTooNarrowForIt(t *testing.T) {
	t.Setenv(skipBannerEnv, "")
	var out bytes.Buffer

	playBanner(ui.NewRail(&out, bannerWidth()-1), "v1.2.3")

	if got := terminal.StripEscapes(out.String()); strings.Contains(got, "┌") {
		t.Errorf("got %q", got)
	}
}

func TestCapstanNoBannerDrawsNothingNotEvenTheStaticWordmark(t *testing.T) {
	t.Setenv(skipBannerEnv, "1")
	var out bytes.Buffer
	r := ui.NewRail(&out, 100)

	playBanner(r, "v1.2.3")
	r.Info("next")

	matchSnapshot(t, terminal.StripEscapes(out.String()))
}
