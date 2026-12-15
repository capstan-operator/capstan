package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func installedBinary(t *testing.T) string {
	t.Helper()
	exe := filepath.Join(t.TempDir(), "capstan")
	if err := os.WriteFile(exe, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}

	return exe
}

func TestSelfUpdateReplacesTheBinaryAndLeavesNothingBehind(t *testing.T) {
	r := serveReleases(t, "v0.2.0", releaseFiles("v0.2.0", "linux", "arm64", []byte("new")))
	exe := installedBinary(t)
	var out bytes.Buffer

	err := replaceBinary(context.Background(), &out, exe, r.server.URL, "v0.1.0", "linux", "arm64")

	if err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(exe); string(got) != "new" {
		t.Errorf("binary = %q, want new", got)
	}
	if info, _ := os.Stat(exe); info.Mode().Perm() != 0o755 {
		t.Errorf("mode = %v", info.Mode().Perm())
	}
	if entries, _ := os.ReadDir(filepath.Dir(exe)); len(entries) != 1 {
		t.Errorf("folder holds %d entries, want only the binary", len(entries))
	}
	if !strings.Contains(out.String(), "from v0.1.0 to v0.2.0") {
		t.Errorf("output = %q", out.String())
	}
}

func TestSelfUpdateKeepsTheBinaryWhenTheChecksumDiffers(t *testing.T) {
	files := releaseFiles("v0.2.0", "linux", "arm64", []byte("new"))
	files["/download/v0.2.0/checksums.txt"] = []byte(strings.Repeat("0", 64) + "  capstan_v0.2.0_linux_arm64.tar.gz\n")
	r := serveReleases(t, "v0.2.0", files)
	exe := installedBinary(t)

	err := replaceBinary(context.Background(), &bytes.Buffer{}, exe, r.server.URL, "v0.1.0", "linux", "arm64")

	if err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
		t.Fatalf("error = %v", err)
	}
	if got, _ := os.ReadFile(exe); string(got) != "old" {
		t.Errorf("binary = %q, want old", got)
	}
	if entries, _ := os.ReadDir(filepath.Dir(exe)); len(entries) != 1 {
		t.Errorf("folder holds %d entries, want only the binary", len(entries))
	}
}

func TestSelfUpdateFailsWhenChecksumsHaveNoEntryForThePlatform(t *testing.T) {
	r := serveReleases(t, "v0.2.0", releaseFiles("v0.2.0", "linux", "arm64", []byte("new")))

	err := replaceBinary(context.Background(), &bytes.Buffer{}, installedBinary(t), r.server.URL, "v0.1.0", "plan9", "mips")

	if err == nil || !strings.Contains(err.Error(), "no entry for capstan_v0.2.0_plan9_mips.tar.gz") {
		t.Fatalf("error = %v", err)
	}
}

func TestSelfUpdateSaysSoWhenAlreadyUpToDate(t *testing.T) {
	r := serveReleases(t, "v0.2.0", releaseFiles("v0.2.0", "linux", "arm64", []byte("new")))
	exe := installedBinary(t)
	var out bytes.Buffer

	err := replaceBinary(context.Background(), &out, exe, r.server.URL, "v0.2.0", "linux", "arm64")

	if err != nil || !strings.Contains(out.String(), "already up to date") {
		t.Fatalf("error = %v, output = %q", err, out.String())
	}
	if r.hits.Load() != 1 {
		t.Errorf("requests = %d, want only the lookup of the latest tag", r.hits.Load())
	}
	if got, _ := os.ReadFile(exe); string(got) != "old" {
		t.Errorf("binary = %q, want old", got)
	}
}

func TestSelfUpdateFailsClearlyWhenTheFolderIsNotWritable(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can write anywhere")
	}
	r := serveReleases(t, "v0.2.0", releaseFiles("v0.2.0", "linux", "arm64", []byte("new")))
	exe := installedBinary(t)
	if err := os.Chmod(filepath.Dir(exe), 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(filepath.Dir(exe), 0o755) })

	err := replaceBinary(context.Background(), &bytes.Buffer{}, exe, r.server.URL, "v0.1.0", "linux", "arm64")

	if err == nil || !strings.Contains(err.Error(), "cannot write to "+filepath.Dir(exe)) {
		t.Fatalf("error = %v", err)
	}
}

func TestSelfUpdateHandsAHomebrewInstallToBrewAndReplacesAnyOtherBinaryItself(t *testing.T) {
	cases := map[string][]string{
		"/opt/homebrew/Caskroom/capstan/0.1.4/capstan":              {"brew", "upgrade", "--cask", "capstan-operator/tap/capstan"},
		"/home/linuxbrew/.linuxbrew/Caskroom/capstan/0.1.4/capstan": {"brew", "upgrade", "--cask", "capstan-operator/tap/capstan"},
		"/Users/ada/.local/bin/capstan":                             nil,
		"/usr/local/bin/capstan":                                    nil,
	}
	for exe, want := range cases {
		if got := packageManagerUpgrade(exe); !slices.Equal(got, want) {
			t.Errorf("packageManagerUpgrade(%q) = %v, want %v", exe, got, want)
		}
	}
}
