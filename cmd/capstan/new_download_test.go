package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/capstan-operator/capstan/console"
)

func starterArchive(t *testing.T) []byte {
	t.Helper()
	files := map[string]string{
		"starter-abc123/go.mod":              "module app\n\ngo 1.27\n",
		"starter-abc123/main.go":             "package main\n\nimport \"" + frameworkModule + "\"\n\nfunc main() { operator.Hello() }\n",
		"starter-abc123/bootstrap/app.go":    "package bootstrap\n",
		"starter-abc123/.git/config":         "x",
		"starter-abc123/bin/tool":            "x",
		"starter-abc123/deploy/crd.yaml":     "x",
		"starter-abc123/../escape.txt":       "x",
		"starter-abc123/a/../../escape2.txt": "x",
	}
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	_ = tw.WriteHeader(&tar.Header{Name: "pax_global_header", Typeflag: tar.TypeXGlobalHeader})
	for name, body := range files {
		_ = tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg})
		_, _ = tw.Write([]byte(body))
	}
	_ = tw.Close()
	_ = gz.Close()

	return buf.Bytes()
}

func frameworkProxy(t *testing.T) *httptest.Server {
	t.Helper()
	const prefix = "/github.com/capstan-operator/capstan/@"
	gomod := "module " + frameworkModule + "\n\ngo 1.27\n"
	var archive bytes.Buffer
	zw := zip.NewWriter(&archive)
	for name, body := range map[string]string{
		"go.mod":      gomod,
		"operator.go": "package operator\n\nfunc Hello() {}\n",
	} {
		w, _ := zw.Create(frameworkModule + "@v0.1.0/" + name)
		_, _ = w.Write([]byte(body))
	}
	_ = zw.Close()

	info := `{"Version":"v0.1.0","Time":"2026-01-01T00:00:00Z"}`
	mux := http.NewServeMux()
	mux.HandleFunc(prefix+"v/list", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("v0.1.0\n")) })
	mux.HandleFunc(prefix+"latest", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(info)) })
	mux.HandleFunc(prefix+"v/v0.1.0.info", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(info)) })
	mux.HandleFunc(prefix+"v/v0.1.0.mod", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(gomod)) })
	mux.HandleFunc(prefix+"v/v0.1.0.zip", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(archive.Bytes()) })
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	return server
}

func TestNewDownloadsTheStarterAndRequiresTheLatestFramework(t *testing.T) {
	proxy := frameworkProxy(t)
	starter := starterArchive(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(starter) }))
	t.Cleanup(server.Close)
	swap(t, &starterURL, server.URL)
	t.Setenv(sourceEnv, "")
	t.Setenv("GOPROXY", proxy.URL)
	t.Setenv("GOSUMDB", "off")
	t.Setenv("GOFLAGS", "-modcacherw")
	t.Setenv("GOMODCACHE", t.TempDir())
	t.Setenv("GOTOOLCHAIN", "local")
	work := t.TempDir()
	t.Chdir(work)

	code := newProject([]string{"demo"}, newFlags{}, stdio(), false)

	if code != 0 {
		t.Fatalf("newProject = %d", code)
	}
	gomod, _ := os.ReadFile(filepath.Join(work, "demo", "go.mod"))
	if !strings.Contains(string(gomod), "require "+frameworkModule+" v0.1.0") || strings.Contains(string(gomod), "replace") {
		t.Errorf("go.mod:\n%s", gomod)
	}
	for _, rel := range []string{"main.go", "bootstrap/app.go"} {
		if _, err := os.Stat(filepath.Join(work, "demo", rel)); err != nil {
			t.Errorf("missing %s", rel)
		}
	}
	for _, rel := range []string{"demo/.git", "demo/bin", "demo/deploy", "escape.txt", "escape2.txt", "demo/escape.txt", "demo/escape2.txt"} {
		if _, err := os.Stat(filepath.Join(work, rel)); err == nil {
			t.Errorf("%s was extracted", rel)
		}
	}
}

func TestNewStopsWhenTheStarterCannotBeDownloaded(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(server.Close)
	swap(t, &starterURL, server.URL)
	t.Setenv(sourceEnv, "")
	work := t.TempDir()
	t.Chdir(work)

	if code := newProject([]string{"demo"}, newFlags{}, stdio(), false); code != 1 {
		t.Errorf("newProject = %d, want 1", code)
	}
}

func TestTheNextStepsAfterNewAreOneLinePerStep(t *testing.T) {
	var out bytes.Buffer

	printNextSteps(console.New(strings.NewReader(""), &out, io.Discard), nextPlan{name: "tunnels", group: "tunnels.capstan-operator.github.io"})

	matchSnapshot(t, out.String())
}

func tarOf(t *testing.T, name string, body []byte) io.Reader {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	_, _ = tw.Write(body)
	_ = tw.Close()
	_ = gz.Close()

	return &buf
}

func TestAStarterArchiveWithABackslashInAnEntryPathIsRefused(t *testing.T) {
	dst := t.TempDir()

	err := extractStarter(tarOf(t, `starter/..\evil.txt`, []byte("x")), dst)

	if err == nil || !strings.Contains(err.Error(), "backslash") {
		t.Fatalf("got %v", err)
	}
}

func TestAStarterArchiveLargerThanTheCapIsRefusedInsteadOfCutShort(t *testing.T) {
	previous := maxStarterSize
	maxStarterSize = 1024
	t.Cleanup(func() { maxStarterSize = previous })

	err := extractStarter(tarOf(t, "starter/big.bin", make([]byte, 4096)), t.TempDir())

	if !errors.Is(err, errStarterTooLarge) {
		t.Fatalf("got %v", err)
	}
}
