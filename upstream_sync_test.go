package operator_test

import (
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"
)

func TestCopiedUpstreamPathsMatchTheirRecordedChecksums(t *testing.T) {
	cmd := exec.Command("go", "run", "./internal/tools/upstreamsync", "-check")
	cmd.Env = append(os.Environ(), "GOWORK=off")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("copied upstream paths were edited, run go run ./internal/tools/upstreamsync to restore them:\n%s", out)
	}
}

type lintExclusions struct {
	Paths []string `json:"paths"`
}

type lintConfig struct {
	Linters struct {
		Exclusions lintExclusions `json:"exclusions"`
	} `json:"linters"`
	Formatters struct {
		Exclusions lintExclusions `json:"exclusions"`
	} `json:"formatters"`
}

func TestTheLintExclusionsListEveryUpstreamPathAndNothingElse(t *testing.T) {
	var upstream struct {
		Paths string `json:"paths"`
	}
	readYAML(t, "UPSTREAM", &upstream)
	var want []string
	for _, path := range strings.Fields(upstream.Paths) {
		want = append(want, "^"+path+"/")
	}
	slices.Sort(want)

	var config lintConfig
	readYAML(t, ".golangci.yml", &config)
	for name, exclusions := range map[string]lintExclusions{"linters": config.Linters.Exclusions, "formatters": config.Formatters.Exclusions} {
		var got []string
		for _, path := range exclusions.Paths {
			if strings.HasPrefix(path, "^") {
				got = append(got, path)
			}
		}
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("%s exclusions in .golangci.yml differ from the paths of UPSTREAM:\n got %q\nwant %q", name, got, want)
		}
	}
}

func readYAML(t *testing.T, file string, into any) {
	t.Helper()
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := yaml.Unmarshal(data, into); err != nil {
		t.Fatalf("%s: %v", file, err)
	}
}
