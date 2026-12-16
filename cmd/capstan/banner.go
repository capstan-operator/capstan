package main

import (
	"os"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/capstan-operator/capstan/internal/terminal"
	"github.com/capstan-operator/capstan/internal/ui"
)

const skipBannerEnv = "CAPSTAN_NO_BANNER"

var wordmark = []string{
	"┌─┐┌─┐┌─┐┌─┐┌┬┐┌─┐┌┐┌",
	"│  ├─┤├─┘└─┐ │ ├─┤│││",
	"└─┘┴ ┴┴  └─┘ ┴ ┴ ┴┘└┘",
}

func showBanner(getenv func(string) string, tty bool, width int) bool {
	switch {
	case !tty,
		automated(getenv),
		getenv("TERM") == "dumb",
		getenv("NO_COLOR") != "",
		getenv(skipBannerEnv) != "":
		return false
	}

	return width >= bannerWidth()
}

func automated(getenv func(string) string) bool { return getenv("CI") != "" }

func bannerWidth() int {
	return lipgloss.Width(wordmark[0])
}

func renderBanner(version string, colors terminal.Colors) string {
	lines := make([]string, 0, len(wordmark)+1)
	for _, line := range wordmark {
		lines = append(lines, terminal.Accent.Paint(line, colors))
	}
	lines = append(lines, terminal.Muted.Paint(version, colors))

	return strings.Join(lines, "\n")
}

func playBanner(r *ui.Rail, version string) {
	if r == nil || !showBanner(os.Getenv, true, r.Columns()) {
		return
	}
	if version == "" {
		version = "dev"
	}
	r.Lines(strings.Split(renderBanner(version, terminal.ANSI), "\n")...)
}
