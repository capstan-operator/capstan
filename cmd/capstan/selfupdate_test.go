package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gkampitakis/go-snaps/snaps"

	"github.com/capstan-operator/capstan/console"
	"github.com/capstan-operator/capstan/process"
)

func consoleInto(out *bytes.Buffer) *console.Console {
	return console.New(strings.NewReader(""), out, out)
}

type fakeCommands struct {
	answers map[string]*process.Result
	calls   []string
}

func (f *fakeCommands) Run(cmd *process.Command) (*process.Result, error) {
	line := cmd.String()
	f.calls = append(f.calls, line)
	if res, ok := f.answers[line]; ok {
		return res, nil
	}

	return nil, process.ErrNotFaked
}

func fakeRunner(answers map[string]*process.Result) (*process.Runner, *fakeCommands) {
	fake := &fakeCommands{answers: answers}
	runner := process.New(process.Options{})
	runner.Fake(fake)

	return runner, fake
}

func serveUnknownSize(t *testing.T, tag string, files map[string][]byte) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/latest", func(w http.ResponseWriter, req *http.Request) {
		http.Redirect(w, req, "/tag/"+tag, http.StatusFound)
	})
	mux.HandleFunc("/download/", func(w http.ResponseWriter, req *http.Request) {
		data, ok := files[req.URL.Path]
		if !ok {
			http.NotFound(w, req)
			return
		}
		_, _ = w.Write(data[:1])
		w.(http.Flusher).Flush()
		_, _ = w.Write(data[1:])
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	return server
}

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

	err := replaceBinary(context.Background(), consoleInto(&out), exe, r.server.URL, "v0.1.0", "linux", "arm64")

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

	err := replaceBinary(context.Background(), consoleInto(&bytes.Buffer{}), exe, r.server.URL, "v0.1.0", "linux", "arm64")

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

	err := replaceBinary(context.Background(), consoleInto(&bytes.Buffer{}), installedBinary(t), r.server.URL, "v0.1.0", "plan9", "mips")

	if err == nil || !strings.Contains(err.Error(), "no entry for capstan_v0.2.0_plan9_mips.tar.gz") {
		t.Fatalf("error = %v", err)
	}
}

func TestSelfUpdateSaysSoWhenAlreadyUpToDate(t *testing.T) {
	r := serveReleases(t, "v0.2.0", releaseFiles("v0.2.0", "linux", "arm64", []byte("new")))
	exe := installedBinary(t)
	var out bytes.Buffer

	err := replaceBinary(context.Background(), consoleInto(&out), exe, r.server.URL, "v0.2.0", "linux", "arm64")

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

	err := replaceBinary(context.Background(), consoleInto(&bytes.Buffer{}), exe, r.server.URL, "v0.1.0", "linux", "arm64")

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

func TestSelfUpdatePrintsEachStepWhenTheDownloadSizeIsKnown(t *testing.T) {
	r := serveReleases(t, "v0.2.0", releaseFiles("v0.2.0", "linux", "arm64", []byte("new")))
	var out bytes.Buffer

	err := replaceBinary(context.Background(), consoleInto(&out), installedBinary(t), r.server.URL, "v0.1.0", "linux", "arm64")

	if err != nil {
		t.Fatal(err)
	}
	snaps.WithConfig(snaps.Raw()).MatchSnapshot(t, out.String())
}

func TestSelfUpdateFetchReportsTheSizeOnlyWhenTheServerSendsIt(t *testing.T) {
	files := releaseFiles("v0.2.0", "linux", "arm64", []byte("new"))
	url := "/download/v0.2.0/capstan_v0.2.0_linux_arm64.tar.gz"
	known := serveReleases(t, "v0.2.0", files)
	unknown := serveUnknownSize(t, "v0.2.0", files)

	totals := map[string]int64{}
	for name, base := range map[string]string{"known": known.server.URL, "unknown": unknown.URL} {
		data, err := fetch(context.Background(), base+url, func(total int64) io.Writer {
			totals[name] = total
			return io.Discard
		})
		if err != nil || !bytes.Equal(data, files[url]) {
			t.Fatalf("%s: err = %v, %d bytes", name, err, len(data))
		}
	}

	if totals["known"] != int64(len(files[url])) || totals["unknown"] != -1 {
		t.Errorf("totals = %v, want the archive size and -1", totals)
	}
}

func TestSelfUpdateUpdatesTheSameWhenTheDownloadSizeIsUnknown(t *testing.T) {
	unknown := serveUnknownSize(t, "v0.2.0", releaseFiles("v0.2.0", "linux", "arm64", []byte("new")))
	exe := installedBinary(t)
	var out bytes.Buffer

	err := replaceBinary(context.Background(), consoleInto(&out), exe, unknown.URL, "v0.1.0", "linux", "arm64")

	if err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(exe); string(got) != "new" {
		t.Errorf("binary = %q, want new", got)
	}
	if !strings.Contains(out.String(), "Downloading capstan v0.2.0\nVerifying the checksum... ok\n") {
		t.Errorf("output = %q", out.String())
	}
}

func TestSelfUpdateStopsAfterTheLookupWhenAlreadyUpToDate(t *testing.T) {
	r := serveReleases(t, "v0.2.0", releaseFiles("v0.2.0", "linux", "arm64", []byte("new")))
	var out bytes.Buffer

	err := replaceBinary(context.Background(), consoleInto(&out), installedBinary(t), r.server.URL, "v0.2.0", "linux", "arm64")

	if err != nil {
		t.Fatal(err)
	}
	snaps.WithConfig(snaps.Raw()).MatchSnapshot(t, out.String())
}

func TestSelfUpdateDoesNotReportASuccessfulVerificationWhenTheChecksumDiffers(t *testing.T) {
	files := releaseFiles("v0.2.0", "linux", "arm64", []byte("new"))
	files["/download/v0.2.0/checksums.txt"] = []byte(strings.Repeat("0", 64) + "  capstan_v0.2.0_linux_arm64.tar.gz\n")
	r := serveReleases(t, "v0.2.0", files)
	var out bytes.Buffer

	err := replaceBinary(context.Background(), consoleInto(&out), installedBinary(t), r.server.URL, "v0.1.0", "linux", "arm64")

	if err == nil {
		t.Fatal("want a checksum error")
	}
	snaps.WithConfig(snaps.Raw()).MatchSnapshot(t, out.String())
}

const goInstallCommand = "go install github.com/capstan-operator/capstan/cmd/capstan@latest"

func TestSelfUpdateAnnouncesGoInstallAndReportsTheNewVersion(t *testing.T) {
	runner, fake := fakeRunner(map[string]*process.Result{
		goInstallCommand:       {},
		"/bin/capstan version": {Output: "capstan v0.3.0\n"},
	})
	var out bytes.Buffer

	err := goInstallLatest(context.Background(), consoleInto(&out), runner, "/bin/capstan")

	if err != nil {
		t.Fatal(err)
	}
	snaps.WithConfig(snaps.Raw()).MatchSnapshot(t, out.String()+strings.Join(fake.calls, "\n")+"\n")
}

func TestSelfUpdateSaysDoneAfterGoInstallWhenTheNewVersionCannotBeRead(t *testing.T) {
	runner, _ := fakeRunner(map[string]*process.Result{
		goInstallCommand:       {},
		"/bin/capstan version": {ExitCode: 1},
	})
	var out bytes.Buffer

	err := goInstallLatest(context.Background(), consoleInto(&out), runner, "/bin/capstan")

	if err != nil {
		t.Fatal(err)
	}
	snaps.WithConfig(snaps.Raw()).MatchSnapshot(t, out.String())
}

func TestSelfUpdateReportsAFailedGoInstall(t *testing.T) {
	runner, _ := fakeRunner(map[string]*process.Result{goInstallCommand: {ExitCode: 1, ErrorOutput: "no network"}})

	err := goInstallLatest(context.Background(), consoleInto(&bytes.Buffer{}), runner, "/bin/capstan")

	if err == nil || !strings.HasPrefix(err.Error(), "go install failed") {
		t.Fatalf("error = %v", err)
	}
}

func TestSelfUpdateAnnouncesBrewAndPassesItsOutputThrough(t *testing.T) {
	command := packageManagerUpgrade("/opt/homebrew/Caskroom/capstan/0.1.4/capstan")
	runner, _ := fakeRunner(map[string]*process.Result{
		"brew upgrade --cask capstan-operator/tap/capstan": {Output: "==> Upgrading capstan\n"},
	})
	var out bytes.Buffer

	err := runPackageManager(context.Background(), consoleInto(&out), runner, command)

	if err != nil {
		t.Fatal(err)
	}
	snaps.WithConfig(snaps.Raw()).MatchSnapshot(t, out.String())
}

func TestSelfUpdateSaysAlreadyUpToDateWhenBrewPrintsNothing(t *testing.T) {
	command := packageManagerUpgrade("/opt/homebrew/Caskroom/capstan/0.1.4/capstan")
	runner, _ := fakeRunner(map[string]*process.Result{"brew upgrade --cask capstan-operator/tap/capstan": {}})
	var out bytes.Buffer

	err := runPackageManager(context.Background(), consoleInto(&out), runner, command)

	if err != nil {
		t.Fatal(err)
	}
	snaps.WithConfig(snaps.Raw()).MatchSnapshot(t, out.String())
}

func TestSelfUpdateReportsAFailedBrewUpgrade(t *testing.T) {
	command := packageManagerUpgrade("/opt/homebrew/Caskroom/capstan/0.1.4/capstan")
	runner, _ := fakeRunner(map[string]*process.Result{"brew upgrade --cask capstan-operator/tap/capstan": {ExitCode: 1}})

	err := runPackageManager(context.Background(), consoleInto(&bytes.Buffer{}), runner, command)

	if err == nil || !strings.HasPrefix(err.Error(), "brew upgrade --cask capstan-operator/tap/capstan failed") {
		t.Fatalf("error = %v", err)
	}
}

type arrivals struct {
	first time.Time
}

func (a *arrivals) Write(p []byte) (int, error) {
	if a.first.IsZero() && strings.Contains(string(p), "first") {
		a.first = time.Now()
	}

	return len(p), nil
}

func TestSelfUpdateShowsCommandOutputWhileTheCommandIsStillRunning(t *testing.T) {
	seen := &arrivals{}
	out := console.New(strings.NewReader(""), seen, io.Discard)
	command := []string{"sh", "-c", "echo first; sleep 1; echo second"}

	err := runPackageManager(context.Background(), out, process.New(process.Options{}), command)
	finished := time.Now()

	if err != nil {
		t.Fatal(err)
	}
	if lead := finished.Sub(seen.first); seen.first.IsZero() || lead < 500*time.Millisecond {
		t.Errorf("first line arrived %v before the command ended, want at least 500ms", lead)
	}
}

func TestSelfUpdateFormatsDownloadSizesForPeople(t *testing.T) {
	cases := map[int64]string{512: "512 B", 1500: "1.5 kB", 41943040: "41.9 MB", 60817408: "60.8 MB"}
	for bytes, want := range cases {
		if got := formatSize(bytes); got != want {
			t.Errorf("formatSize(%d) = %q, want %q", bytes, got, want)
		}
	}
}

func TestAnArchiveWithABinaryOverTheCapIsRefusedInsteadOfTruncated(t *testing.T) {
	previous := maxBinarySize
	maxBinarySize = 1024
	t.Cleanup(func() { maxBinarySize = previous })
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	_ = tw.WriteHeader(&tar.Header{Name: "capstan", Mode: 0o755, Size: 4096, Typeflag: tar.TypeReg})
	_, _ = tw.Write(make([]byte, 4096))
	_ = tw.Close()
	_ = gz.Close()

	_, err := extractBinary(buf.Bytes())

	if err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Fatalf("got %v", err)
	}
}
