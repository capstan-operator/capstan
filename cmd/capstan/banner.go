package main

import (
	"context"
	"io"
	"os"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/capstan-operator/capstan/internal/terminal"
	"github.com/capstan-operator/capstan/internal/ui"
	"github.com/capstan-operator/capstan/internal/ui/banner"
)

const skipBannerEnv = "CAPSTAN_NO_BANNER"

var wordmark = []string{
	"┌─┐┌─┐┌─┐┌─┐┌┬┐┌─┐┌┐┌",
	"│  ├─┤├─┘└─┐ │ ├─┤│││",
	"└─┘┴ ┴┴  └─┘ ┴ ┴ ┴┘└┘",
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
	if r == nil {
		return
	}
	if os.Getenv(skipBannerEnv) != "" {
		return
	}
	if version == "" {
		version = "dev"
	}
	if r.Draw(func(out io.Writer) bool { return banner.Play(context.Background(), out, version) }) {
		return
	}
	if r.Columns() >= bannerWidth() {
		r.Lines(strings.Split(renderBanner(version, terminal.ANSI), "\n")...)
	}
}
