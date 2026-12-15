package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/gkampitakis/go-snaps/snaps"
)

func starterApp(t *testing.T) []byte {
	t.Helper()
	src, err := os.ReadFile(filepath.Join("testdata", "starter_app.go"))
	if err != nil {
		t.Fatal(err)
	}
	return src
}

func TestNamingTheOperatorSetsTheNameAndKeepsTheCommentsAndTheRestOfTheStarter(t *testing.T) {
	got, err := setOperatorName(starterApp(t), "demo")
	if err != nil {
		t.Fatal(err)
	}

	snaps.WithConfig(snaps.Raw()).MatchSnapshot(t, string(got))
}

func TestNamingTheOperatorFailsWhenTheOptionsLiteralHasNoStarterName(t *testing.T) {
	for name, src := range map[string]string{
		"no Name field":     "package bootstrap\n\nvar o = operator.Options{Group: \"g\"}\n",
		"a renamed starter": "package bootstrap\n\nvar o = operator.Options{Name: \"mine\"}\n",
		"a Name elsewhere":  "package bootstrap\n\nvar o = other.Settings{Name: \"app\"}\n",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := setOperatorName([]byte(src), "demo")

			if !errors.Is(err, errNoNameField) {
				t.Errorf("got %v, want %v", err, errNoNameField)
			}
		})
	}
}

func TestNamingTheOperatorRefusesSourceThatDoesNotParse(t *testing.T) {
	_, err := setOperatorName([]byte("package"), "demo")

	if err == nil || errors.Is(err, errNoNameField) {
		t.Errorf("got %v, want a parse error", err)
	}
}
