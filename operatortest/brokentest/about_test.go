package brokentest_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/operatortest/brokentest/fixture"
)

func TestAboutStillShowsTheRestWhenTheKindsCannotBeListed(t *testing.T) {
	var stdout, stderr bytes.Buffer

	code := operator.Execute(t.Context(), operator.Options{Name: "lonely", Group: "broken.example.com", Resources: fixture.Resources}, []string{"about"}, strings.NewReader(""), &stdout, &stderr)

	out := stdout.String() + stderr.String()
	if code != 0 {
		t.Fatalf("code = %d:\n%s", code, out)
	}
	for _, want := range []string{"lonely", "Metrics port", "cannot list the kinds", "must be cluster-scoped"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
}
