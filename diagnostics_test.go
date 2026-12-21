package operator

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gkampitakis/go-snaps/snaps"

	"k8s.io/client-go/kubernetes/fake"

	"github.com/capstan-operator/capstan/console"
)

func TestAnEmptyKubeconfigMakesTheCommandsSayNoKubeconfigWasFound(t *testing.T) {
	empty := filepath.Join(t.TempDir(), "config")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KUBECONFIG", empty)

	_, err := clusterConfig()

	matchSnapshot(t, renderedText(err))
}

func TestExplainWithoutAKubeconfigAlsoOffersTheKubeconfigFlag(t *testing.T) {
	empty := filepath.Join(t.TempDir(), "config")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	_, err := restConfigFor(clusterFlags{kubeconfig: empty})

	matchSnapshot(t, renderedText(err))
}

func TestExplainWithoutALocalOperatorNorAKubeconfigSaysWhyItAsksTheCluster(t *testing.T) {
	empty := filepath.Join(t.TempDir(), "config")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	c := console.New(strings.NewReader(""), &strings.Builder{}, &strings.Builder{})
	c.Args = []string{"lantern/porch", "--kubeconfig=" + empty}

	err := explain{lanternOptions()}.runWith(t.Context(), c, clusterSetup{dir: t.TempDir(), restCfg: restConfigFor})

	matchSnapshot(t, renderedText(err))
}

func matchSnapshot(t *testing.T, text string) {
	t.Helper()
	snaps.WithConfig(snaps.Raw()).MatchSnapshot(t, text)
}

func TestAKubeconfigThatDoesNotExistSaysNoKubeconfigWasFound(t *testing.T) {
	t.Setenv("KUBECONFIG", filepath.Join(t.TempDir(), "missing"))

	_, err := clusterConfig()

	matchSnapshot(t, renderedText(err))
}

func TestBuildCheckListsEachFileThatDiffersAndSaysToRunBuild(t *testing.T) {
	want := map[string][]byte{
		"operator/deployment.yaml": []byte("kind: Deployment\nreplicas: 3\n"),
		"operator/service.yaml":    []byte("kind: Service\n"),
	}

	err := checkFiles(filepath.Join("testdata", "deploy-stale"), want)

	matchSnapshot(t, renderedText(err))
}

func TestBuildWithAnEmptyOutFolderSaysToPassOne(t *testing.T) {
	c := console.New(strings.NewReader(""), &strings.Builder{}, &strings.Builder{})

	err := build{}.execute(t.Context(), c, buildFlags{out: " "})

	matchSnapshot(t, renderedText(err))
}

func TestExplainOfAnOperatorWithoutControllersSaysHowToAddOne(t *testing.T) {
	c := console.New(strings.NewReader(""), &strings.Builder{}, &strings.Builder{})
	c.Args = []string{"lantern/porch"}

	err := explain{Options{}}.runWith(t.Context(), c, clusterSetup{dir: t.TempDir()})

	matchSnapshot(t, renderedText(err))
}

func TestExplainOfAKindTheOperatorNeverReconciledSaysToCreateOne(t *testing.T) {
	setup, _ := devSetup(t, newTraceStore(10), true)

	_, err := explainOutput(t, setup, "", "lantern")

	matchSnapshot(t, renderedText(err))
}

func TestExplainOfAnObjectTheOperatorDoesNotKnowSaysToPickOne(t *testing.T) {
	setup, _ := devSetup(t, lanternStore(), true)

	_, err := explainOutput(t, setup, "", "lantern/ghost", "-n", "default")

	matchSnapshot(t, renderedText(err))
}

func TestAClusterWithoutReadyPodsAndWithoutALeaseSaysHowToPickThePod(t *testing.T) {
	_, err := leaderPod(t.Context(), fake.NewClientset(), clusterTarget{namespace: "ops", lease: "lights", app: "lights"})

	matchSnapshot(t, renderedText(err))
}
