package operator_test

import (
	"os"
	"os/exec"
	"testing"
)

func TestCopiedUpstreamPathsMatchTheirRecordedChecksums(t *testing.T) {
	cmd := exec.Command("go", "run", "./internal/tools/upstreamsync", "-check")
	cmd.Env = append(os.Environ(), "GOWORK=off")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("copied upstream paths were edited, run go run ./internal/tools/upstreamsync to restore them:\n%s", out)
	}
}
