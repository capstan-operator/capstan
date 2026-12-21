package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gkampitakis/go-snaps/snaps"
)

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
	write(t, filepath.Join(source, "pkg", "pkg.go"), string(sourceFile(t)))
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
	write(t, filepath.Join(dir, "pkg", "pkg.go"), string(sourceFile(t))+"\nconst Latest = true\n")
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

func sourceFile(t *testing.T) []byte {
	t.Helper()
	src, err := os.ReadFile(filepath.Join("testdata", "pkg.go.txt"))
	if err != nil {
		t.Fatal(err)
	}
	return src
}

func TestSyncFailsWhenAnExcludeEntryMatchesNoUpstreamFile(t *testing.T) {
	root, source := fixture(t)
	upstream, _ := os.ReadFile(filepath.Join(root, "UPSTREAM"))
	write(t, filepath.Join(root, "UPSTREAM"), strings.Replace(string(upstream), "pkg/needs_laravel_test.go", "pkg/gone_test.go", 1))
	err := run([]string{"-root", root, "-source", source})
	if err == nil || !strings.Contains(err.Error(), "exclude pkg/gone_test.go") {
		t.Fatalf("err = %v", err)
	}
}

func TestSyncFailsWhenARewriteEntryMatchesNothing(t *testing.T) {
	root, source := fixture(t)
	upstream, _ := os.ReadFile(filepath.Join(root, "UPSTREAM"))
	write(t, filepath.Join(root, "UPSTREAM"), strings.Replace(string(upstream), "Laravel-Go => Capstan", "Nowhere => Capstan", 1))
	err := run([]string{"-root", root, "-source", source})
	if err == nil || !strings.Contains(err.Error(), "rewrite Nowhere") {
		t.Fatalf("err = %v", err)
	}
}

func TestLatestLeavesUpstreamUntouchedWhenACopyFails(t *testing.T) {
	root, source := fixture(t)
	dir := strings.TrimPrefix(source, "file://")
	gitIn(t, dir, "rm", "-q", "-r", "other")
	gitIn(t, dir, "commit", "-q", "-m", "drop other")
	branch := gitIn(t, dir, "branch", "--show-current")
	before, _ := os.ReadFile(filepath.Join(root, "UPSTREAM"))
	if err := run([]string{"-root", root, "-source", source, "-latest", branch}); err == nil {
		t.Fatal("sync passed with a missing path")
	}
	after, _ := os.ReadFile(filepath.Join(root, "UPSTREAM"))
	if string(before) != string(after) {
		t.Fatalf("UPSTREAM was rewritten:\n%s", after)
	}
}

func TestDropRemovesTheFunctionItsCommentAndTheImportOnlyItUsed(t *testing.T) {
	src := "package pkg\n\nimport (\n\t\"fmt\"\n\t\"go.laravel.com/config\"\n)\n\n// Keep stays.\nfunc Keep() { fmt.Println() }\n\n// Gone goes with this comment.\nfunc Gone() bool { return config.On }\n"

	got, err := dropDecls([]byte(src), "pkg.go", "pkg/pkg.go", []string{"Gone"}, map[string]bool{})
	if err != nil {
		t.Fatal(err)
	}

	snaps.MatchSnapshot(t, string(got))
}

func TestSyncFailsWhenADropEntryMatchesNoFunction(t *testing.T) {
	root, source := fixture(t)
	upstream, _ := os.ReadFile(filepath.Join(root, "UPSTREAM"))
	write(t, filepath.Join(root, "UPSTREAM"), strings.Replace(string(upstream), "rewrite:\n", "drop:\n  pkg/pkg.go Nowhere\nrewrite:\n", 1))
	err := run([]string{"-root", root, "-source", source})
	if err == nil || !strings.Contains(err.Error(), "drop pkg/pkg.go Nowhere") {
		t.Fatalf("err = %v", err)
	}
}
