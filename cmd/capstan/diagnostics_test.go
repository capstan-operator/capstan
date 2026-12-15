package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/capstan-operator/capstan/internal/diag"
)

func renderedText(err error) string {
	var out strings.Builder
	diag.Render(&out, err, false)

	return out.String()
}

func TestDevWithoutAnyKubeconfigSaysNoKubeconfigWasFoundAndOffersTheFlag(t *testing.T) {
	_, err := resolveCluster("", "", "", t.TempDir())

	matchSnapshot(t, renderedText(err))
}

func TestDevWithAKubeconfigFlagThatPointsToNothingSaysNoKubeconfigWasFound(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing")

	_, err := resolveCluster(missing, "", "", "")

	matchSnapshot(t, strings.ReplaceAll(renderedText(err), missing, "<kubeconfig>"))
}

func TestDevWithAKubeconfigInTheHomeFolderFindsIt(t *testing.T) {
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".kube"), 0o755); err != nil {
		t.Fatal(err)
	}
	file := writeKubeconfig(t, filepath.Join(home, ".kube"), "work", map[string]string{"work": "https://api.example.com"})
	if err := os.Rename(file, filepath.Join(home, ".kube", "config")); err != nil {
		t.Fatal(err)
	}

	got, err := resolveCluster("", "", "", home)

	if err != nil || got.context != "work" {
		t.Fatalf("context=%q err=%v", got.context, err)
	}
}

func TestANonEmptyProjectFolderIsRefusedWithAHelpLine(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.MkdirAll("demo", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join("demo", "keep.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	err := checkTarget("demo")

	matchSnapshot(t, renderedText(err))
}

func TestATypoOfACLICommandOutsideAProjectSuggestsTheCommand(t *testing.T) {
	out, code := operatorIn(t, t.TempDir(), nil, "slef-update")

	if code != 1 {
		t.Fatalf("code=%d\n%s", code, out)
	}
	matchSnapshot(t, out[strings.Index(out, "error:"):])
}

func TestAProjectCommandOutsideAProjectStillSaysItIsNotInAProject(t *testing.T) {
	out, code := operatorIn(t, t.TempDir(), nil, "migrate")

	if code != 1 {
		t.Fatalf("code=%d\n%s", code, out)
	}
	matchSnapshot(t, out[strings.Index(out, "error:"):])
}

func TestAnUnrelatedWordOutsideAProjectStillSaysItIsNotInAProject(t *testing.T) {
	out, code := operatorIn(t, t.TempDir(), nil, "zzzzzz")

	if code != 1 {
		t.Fatalf("code=%d\n%s", code, out)
	}
	matchSnapshot(t, out[strings.Index(out, "error:"):])
}
