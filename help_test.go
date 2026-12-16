package operator_test

import (
	"strings"
	"testing"

	"github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/console"
)

func TestEveryBuiltinShortIsOneLineUnderSixtyCharactersWithoutAFinalPeriod(t *testing.T) {
	for _, cmd := range operator.BuiltinCommands(t.Context(), console.New(strings.NewReader(""), &strings.Builder{}, &strings.Builder{})) {
		t.Run(cmd.Name(), func(t *testing.T) {
			if cmd.Short == "" || len(cmd.Short) >= 60 || strings.HasSuffix(cmd.Short, ".") || strings.Contains(cmd.Short, "\n") {
				t.Errorf("short %q must be one line, under 60 characters, with no final period", cmd.Short)
			}
		})
	}
}

func TestEveryUsageLineOfTheBinaryNamesCapstanWhateverTheOperatorIsCalled(t *testing.T) {
	opts := operator.Options{Name: "demo"}
	for _, args := range [][]string{{"--help"}, {"list", "--help"}, {"help", "help"}, {"build", "--help"}, {"make:resource", "--help"}, {"explain", "--help"}, {"apply", "--help"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			code, stdout, _ := execute(t, opts, args...)

			if code != 0 || strings.Contains(stdout, "demo") || !strings.Contains(stdout, "  capstan ") {
				t.Errorf("code=%d, want help whose usage names capstan and not demo:\n%s", code, stdout)
			}
		})
	}
}

func TestHelpOfEachBuiltinMatchesItsSnapshot(t *testing.T) {
	for _, name := range []string{"about", "apply", "build", "install", "make:resource", "make:settings", "make:version", "schedule:list"} {
		t.Run(name, func(t *testing.T) {
			code, stdout, stderr := execute(t, operator.Options{Name: "demo"}, name, "--help")

			if code != 0 || stderr != "" {
				t.Fatalf("code=%d stderr=%q", code, stderr)
			}
			matchSnapshot(t, stdout)
		})
	}
}

func TestHelpOfACommandIsTheSameWhetherAskedWithHelpOrWithTheFlag(t *testing.T) {
	for _, name := range []string{"build", "run", "make:resource"} {
		t.Run(name, func(t *testing.T) {
			_, flagged, _ := execute(t, operator.Options{Name: "demo"}, name, "--help")
			_, named, _ := execute(t, operator.Options{Name: "demo"}, "help", name)

			if flagged != named {
				t.Errorf("help %s differs from %s --help:\n%s\n---\n%s", name, name, named, flagged)
			}
		})
	}
}

func TestTheListOfTheBinaryIsAHeadingOverNameAndDescriptionColumns(t *testing.T) {
	_, stdout, _ := execute(t, operator.Options{Name: "demo"}, "list")

	matchSnapshot(t, stdout)
}
