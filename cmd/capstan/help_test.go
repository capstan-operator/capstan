package main

import (
	"regexp"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

const maxShort = 60

func allCommands(cmd *cobra.Command) []*cobra.Command {
	all := []*cobra.Command{cmd}
	for _, child := range cmd.Commands() {
		all = append(all, allCommands(child)...)
	}

	return all
}

func cliRoot() *cobra.Command {
	var code int
	root := newRoot(&code, nil)
	root.InitDefaultHelpCmd()
	root.InitDefaultCompletionCmd()

	return root
}

func TestEveryShortIsOneLineUnderSixtyCharactersWithoutAFinalPeriod(t *testing.T) {
	for _, cmd := range allCommands(cliRoot()) {
		t.Run(cmd.CommandPath(), func(t *testing.T) {
			if cmd.Short == "" || len(cmd.Short) >= maxShort || strings.HasSuffix(cmd.Short, ".") || strings.Contains(cmd.Short, "\n") {
				t.Errorf("short %q must be one line, under %d characters, with no final period", cmd.Short, maxShort)
			}
		})
	}
}

func TestEveryUsageLineNamesCapstan(t *testing.T) {
	for _, cmd := range allCommands(cliRoot()) {
		t.Run(cmd.CommandPath(), func(t *testing.T) {
			if line := cmd.UseLine(); !strings.HasPrefix(line, "capstan") {
				t.Errorf("usage line %q does not start with capstan", line)
			}
		})
	}
}

func TestEveryMainCommandHasAnExample(t *testing.T) {
	root := cliRoot()
	for _, name := range []string{"new", "dev", "fmt", "test", "build", "make:resource", "make:version", "make:settings", "explain", "migrate"} {
		cmd, _, err := root.Find([]string{name})
		if err != nil || cmd.Example == "" {
			t.Errorf("%s has no example (%v)", name, err)
		}
	}
}

func TestTheHelpOfEachCommandOutsideAProjectMatchesItsSnapshot(t *testing.T) {
	for _, cmd := range cliRoot().Commands() {
		if cmd.Name() == "completion" || cmd.Name() == "help" {
			continue
		}
		t.Run(cmd.Name(), func(t *testing.T) {
			out, code := operatorIn(t, t.TempDir(), nil, cmd.Name(), "--help")

			if code != 0 {
				t.Fatalf("code=%d out=%s", code, out)
			}
			matchSnapshot(t, out)
		})
	}
}

func TestHelpOfACommandIsTheSameWhetherAskedWithHelpOrWithTheFlag(t *testing.T) {
	dir := t.TempDir()
	for _, cmd := range cliRoot().Commands() {
		if cmd.Name() == "completion" {
			continue
		}
		t.Run(cmd.Name(), func(t *testing.T) {
			flagged, _ := operatorIn(t, dir, nil, cmd.Name(), "--help")
			named, _ := operatorIn(t, dir, nil, "help", cmd.Name())

			if flagged != named {
				t.Errorf("capstan help %s differs from capstan %s --help:\n%s\n---\n%s", cmd.Name(), cmd.Name(), named, flagged)
			}
		})
	}
}

func TestHelpOfAProjectCommandInsideAProjectIsTheHelpOutsideOneAndNamesCapstan(t *testing.T) {
	project, _ := createdProject(t)
	outside := t.TempDir()
	for _, cmd := range cliRoot().Commands() {
		if cmd.GroupID != projectGroup {
			continue
		}
		t.Run(cmd.Name(), func(t *testing.T) {
			inside, code := operatorIn(t, project, nil, cmd.Name(), "--help")
			named, _ := operatorIn(t, project, nil, "help", cmd.Name())
			away, _ := operatorIn(t, outside, nil, cmd.Name(), "--help")

			if code != 0 || inside != away || inside != named {
				t.Errorf("help differs, code=%d:\ninside:\n%s\noutside:\n%s\nnamed:\n%s", code, inside, away, named)
			}
		})
	}
}

var titleVersion = regexp.MustCompile(`(?m)^Capstan CLI \S+$`)

func TestListOutsideAProjectIsATitleUsageAndTheCLICommandsAndSaysProjectCommandsAppearInsideOne(t *testing.T) {
	out, code := operatorIn(t, t.TempDir(), nil, "list")

	if code != 0 {
		t.Fatalf("code=%d out=%s", code, out)
	}
	matchSnapshot(t, titleVersion.ReplaceAllString(out, "Capstan CLI <version>"))
}

func TestListInsideAProjectIsTheCLICommandsThenTheProjectCommandsUnderTheirOwnHeading(t *testing.T) {
	project, _ := createdProject(t)

	out, code := operatorIn(t, project, nil, "list")

	if code != 0 {
		t.Fatalf("code=%d out=%s", code, out)
	}
	matchSnapshot(t, titleVersion.ReplaceAllString(out, "Capstan CLI <version>"))
}

func TestListWritesNoEscapeSequenceWhenOutputIsNotATerminal(t *testing.T) {
	out, _ := operatorIn(t, t.TempDir(), nil, "list")

	if strings.Contains(out, "\x1b") {
		t.Errorf("list has an escape sequence: %q", out)
	}
}
