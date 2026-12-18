package roottest_test

import (
	"strings"
	"testing"

	"github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/operatortest"
	"github.com/capstan-operator/capstan/operatortest/roottest/fixture"
)

func TestARuleOnTheRootObjectFailsWithTheMetadataPathAndNotNil(t *testing.T) {
	cluster := operatortest.New(t, operator.Options{Resources: fixture.Resources, Name: "teams", Group: fixture.GroupVersion.Group})
	team := &fixture.Team{Name: "a-very-long-team-name", Namespace: cluster.Namespace()}

	err := cluster.Client().Create(t.Context(), team)

	if err == nil {
		t.Fatal("the long name was accepted")
	}
	if want := "metadata: Invalid value: The name must be at most 10 characters."; !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "<nil>") {
		t.Fatalf("err = %v, want %q and no <nil>", err, want)
	}
}
