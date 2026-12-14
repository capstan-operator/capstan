package config_test

import (
	"strings"
	"testing"

	"github.com/capstan-operator/capstan/config"
	"github.com/capstan-operator/capstan/console"
)

func TestAnOperatorNeverRunsInProduction(t *testing.T) {
	if got := config.From(t.Context()).App.Env; got == config.Production {
		t.Fatalf("env = %q", got)
	}
}

func TestConfirmToProceedReturnsTrueWithoutPrompting(t *testing.T) {
	var out strings.Builder
	c := console.New(strings.NewReader(""), &out, &out)

	proceed, err := c.ConfirmToProceed(t.Context(), false)

	if err != nil || !proceed || out.Len() != 0 {
		t.Fatalf("proceed = %v, err = %v, output = %q", proceed, err, out.String())
	}
}
