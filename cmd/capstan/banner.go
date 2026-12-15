package main

import (
	"fmt"
	"io"
	"os"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/capstan-operator/capstan/internal/terminal"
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

func printBanner(out io.Writer) {
	if !showBanner(os.Getenv, terminal.IsTerminal(out), terminal.Columns(out)) {
		return
	}
	version := installedVersion()
	if version == "" {
		version = "dev"
	}
	_, _ = fmt.Fprintf(out, "%s\n\n", renderBanner(version, terminal.Detect(out)))
}

const boxFrame = 4

func boxSteps(title string, steps []string, colors terminal.Colors) string {
	lines := make([]string, 0, len(steps)+2)
	lines = append(lines, terminal.Bold(title, colors), "")
	for _, step := range steps {
		for line := range strings.SplitSeq(step, "\n") {
			lines = append(lines, terminal.Accent.Paint(line, colors))
		}
	}
	box := lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).Padding(0, 1)

	return box.Render(strings.Join(lines, "\n"))
}
