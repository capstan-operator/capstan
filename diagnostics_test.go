package operator

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gkampitakis/go-snaps/snaps"

	"github.com/capstan-operator/capstan/console"
)

func TestWithoutAClusterInTheKubeconfigTheCommandsSayNoClusterIsReachable(t *testing.T) {
	empty := filepath.Join(t.TempDir(), "config")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KUBECONFIG", empty)

	_, err := clusterConfig()

	matchSnapshot(t, renderedText(err))
}

func TestExplainWithoutAClusterAlsoOffersTheKubeconfigAndContextFlags(t *testing.T) {
	empty := filepath.Join(t.TempDir(), "config")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	_, err := restConfigFor(explainArgs{kubeconfig: empty})

	matchSnapshot(t, renderedText(err))
}

func TestExplainWithoutALocalOperatorNorAClusterSaysWhyItAsksTheCluster(t *testing.T) {
	empty := filepath.Join(t.TempDir(), "config")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	c := console.New(strings.NewReader(""), &strings.Builder{}, &strings.Builder{})
	c.Args = []string{"lantern/porch", "--kubeconfig=" + empty}

	err := explain{lanternOptions()}.runWith(t.Context(), c, explainSetup{dir: t.TempDir(), restCfg: restConfigFor})

	matchSnapshot(t, renderedText(err))
}

func matchSnapshot(t *testing.T, text string) {
	t.Helper()
	snaps.WithConfig(snaps.Raw()).MatchSnapshot(t, text)
}
