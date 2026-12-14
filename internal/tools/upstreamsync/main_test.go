package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gkampitakis/go-snaps/snaps"
)

const sourceFile = `package pkg

import (
	"fmt"

	"go.laravel.com/internal/scope"
	other "go.laravel.com/log"
	"go.laravel.com.evil/x"
)

// Laravel calls this and Laravel-Go answers.
func Run() { fmt.Println(scope.X, other.Y, x.Z) }

var (
	module = "go.laravel.com"
	nested = "go.laravel.com/sms"
	raw    = ` + "`go.laravel.com/raw`" + `
	other2 = "go.laravel.com.evil"
	prose  = "see go.laravel.com/docs"
	agent  = "Laravel-Go"
	other3 = "Laravel is untouched"
)
`

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@t"}, args...)...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func fixture(t *testing.T) (root, source string) {
	t.Helper()
	source = t.TempDir()
	gitIn(t, source, "init", "-q")
	gitIn(t, source, "config", "uploadpack.allowFilter", "true")
	gitIn(t, source, "config", "uploadpack.allowAnySHA1InWant", "true")
	write(t, filepath.Join(source, "pkg", "pkg.go"), sourceFile)
	write(t, filepath.Join(source, "pkg", "testdata", "snap.txt"), "snapshot\n")
	write(t, filepath.Join(source, "pkg", "needs_laravel_test.go"), "package pkg\n")
	write(t, filepath.Join(source, "other", "other.go"), "package other\n")
	gitIn(t, source, "add", ".")
	gitIn(t, source, "commit", "-q", "-m", "init")
	commit := gitIn(t, source, "rev-parse", "HEAD")

	root = t.TempDir()
	write(t, filepath.Join(root, "go.mod"), "module example.com/local\n\ngo 1.27\n")
	write(t, filepath.Join(root, "pkg", "stale.go"), "package pkg\n")
	write(t, filepath.Join(root, "UPSTREAM"), "repository: https://example.com/up\nversion: v1.0.0\ncommit: "+commit+"\ndate: 2026-01-01T00:00:00Z\npaths:\n  pkg\n  other\nexclude:\n  pkg/needs_laravel_test.go needs the laravel app\nrewrite:\n  Laravel calls => Capstan calls\n  Laravel-Go => Capstan\n")
	return root, "file://" + source
}

func TestSyncRewritesImportsAndRecordsChecksums(t *testing.T) {
	root, source := fixture(t)
	if err := run([]string{"-root", root, "-source", source}); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(filepath.Join(root, "pkg", "pkg.go"))
	snaps.MatchSnapshot(t, string(got))
	upstream, _ := os.ReadFile(filepath.Join(root, "UPSTREAM"))
	snaps.MatchSnapshot(t, strings.ReplaceAll(string(upstream), upstreamCommit(t, root), "<commit>"))
}

func upstreamCommit(t *testing.T, root string) string {
	t.Helper()
	u, err := readUpstream(filepath.Join(root, "UPSTREAM"))
	if err != nil {
		t.Fatal(err)
	}
	return u.Commit
}

func TestSyncRemovesFilesThatUpstreamDoesNotHave(t *testing.T) {
	root, source := fixture(t)
	if err := run([]string{"-root", root, "-source", source}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "pkg", "stale.go")); !os.IsNotExist(err) {
		t.Fatalf("stale.go still exists: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "pkg", "testdata", "snap.txt")); err != nil {
		t.Fatalf("upstream snapshot was not copied: %v", err)
	}
}

func TestSyncSkipsExcludedFilesAndKeepsThemInUpstream(t *testing.T) {
	root, source := fixture(t)
	if err := run([]string{"-root", root, "-source", source}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "pkg", "needs_laravel_test.go")); !os.IsNotExist(err) {
		t.Fatalf("excluded file was copied: %v", err)
	}
	upstream, _ := os.ReadFile(filepath.Join(root, "UPSTREAM"))
	if !strings.Contains(string(upstream), "exclude:\n  pkg/needs_laravel_test.go needs the laravel app\nrewrite:\n  Laravel calls => Capstan calls\n  Laravel-Go => Capstan\n") {
		t.Fatalf("exclude section was lost:\n%s", upstream)
	}
}

func TestLatestMovesUpstreamToTheBranchHeadWithItsDescribedVersion(t *testing.T) {
	root, source := fixture(t)
	dir := strings.TrimPrefix(source, "file://")
	gitIn(t, dir, "tag", "v1.0.0")
	write(t, filepath.Join(dir, "pkg", "pkg.go"), "package pkg\n\nconst Latest = true\n")
	gitIn(t, dir, "commit", "-q", "-am", "second")
	head := gitIn(t, dir, "rev-parse", "HEAD")
	branch := gitIn(t, dir, "branch", "--show-current")

	if err := run([]string{"-root", root, "-source", source, "-latest", branch}); err != nil {
		t.Fatal(err)
	}

	u, err := readUpstream(filepath.Join(root, "UPSTREAM"))
	if err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(filepath.Join(root, "pkg", "pkg.go"))
	snaps.MatchSnapshot(t, strings.ReplaceAll(u.Version, head[:7], "<short>")+"\n"+string(got))
	if u.Commit != head {
		t.Fatalf("commit = %s, want %s", u.Commit, head)
	}
}

func TestCheckPassesRightAfterASync(t *testing.T) {
	root, source := fixture(t)
	if err := run([]string{"-root", root, "-source", source}); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"-root", root, "-check"}); err != nil {
		t.Fatal(err)
	}
}

func TestCheckListsEveryPathWhoseFilesWereEditedAddedOrRemoved(t *testing.T) {
	root, source := fixture(t)
	if err := run([]string{"-root", root, "-source", source}); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(root, "pkg", "pkg.go"), "package pkg\n")
	if err := os.Remove(filepath.Join(root, "other", "other.go")); err != nil {
		t.Fatal(err)
	}
	differing, err := check(root)
	if err != nil {
		t.Fatal(err)
	}
	snaps.MatchSnapshot(t, strings.Join(differing, "\n"))
	if err := run([]string{"-root", root, "-check"}); err == nil {
		t.Fatal("check passed on an edited tree")
	}
}

func TestCheckFailsWhenNoChecksumWasRecorded(t *testing.T) {
	root, _ := fixture(t)
	if err := run([]string{"-root", root, "-check"}); err == nil {
		t.Fatal("check passed without recorded checksums")
	}
}
