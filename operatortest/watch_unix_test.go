//go:build unix

package operatortest

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestChildrenAreFoundInProcWhenPgrepIsMissing(t *testing.T) {
	proc := t.TempDir()
	for pid, stat := range map[string]string{
		"11": "11 (etcd) S 7 11 11 0",
		"12": "12 (kube (api) server) S 7 12 12 0",
		"13": "13 (other) S 99 13 13 0",
	} {
		if err := os.MkdirAll(filepath.Join(proc, pid), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(proc, pid, "stat"), []byte(stat), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	pids, err := childrenInProc("7", proc)

	slices.Sort(pids)
	if err != nil || !slices.Equal(pids, []string{"11", "12"}) {
		t.Fatalf("pids = %v, err = %v", pids, err)
	}
}

func TestNoChildrenCanBeFoundWithoutPgrepOrProcAndTheErrorSaysSo(t *testing.T) {
	if _, err := childrenInProc("7", t.TempDir()); err == nil {
		t.Fatal("want an error")
	}
}
