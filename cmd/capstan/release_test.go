package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

type releases struct {
	server *httptest.Server
	hits   atomic.Int32
}

func serveReleases(t *testing.T, tag string, files map[string][]byte) *releases {
	t.Helper()
	r := &releases{}
	mux := http.NewServeMux()
	mux.HandleFunc("/latest", func(w http.ResponseWriter, req *http.Request) {
		r.hits.Add(1)
		if tag == "" {
			http.Error(w, "nope", http.StatusInternalServerError)
			return
		}
		http.Redirect(w, req, "/tag/"+tag, http.StatusFound)
	})
	mux.HandleFunc("/download/", func(w http.ResponseWriter, req *http.Request) {
		r.hits.Add(1)
		data, ok := files[req.URL.Path]
		if !ok {
			http.NotFound(w, req)
			return
		}
		_, _ = w.Write(data)
	})
	r.server = httptest.NewServer(mux)
	t.Cleanup(r.server.Close)

	return r
}

func useReleases(t *testing.T, r *releases, installed string) string {
	t.Helper()
	cache := t.TempDir()
	swap(t, &releasesURL, r.server.URL)
	swap(t, &version, installed)
	swap(t, &cacheDir, func() (string, error) { return cache, nil })
	t.Setenv(skipUpdateCheckEnv, "")
	t.Setenv("CI", "")
	t.Setenv("NO_COLOR", "")

	return cache
}

func swap[T any](t *testing.T, target *T, value T) {
	t.Helper()
	old := *target
	*target = value
	t.Cleanup(func() { *target = old })
}

func releaseFiles(tag, goos, goarch string, binary []byte) map[string][]byte {
	var archive bytes.Buffer
	gz := gzip.NewWriter(&archive)
	tw := tar.NewWriter(gz)
	_ = tw.WriteHeader(&tar.Header{Name: "capstan", Mode: 0o755, Size: int64(len(binary)), Typeflag: tar.TypeReg})
	_, _ = tw.Write(binary)
	_ = tw.Close()
	_ = gz.Close()

	name := fmt.Sprintf("capstan_%s_%s_%s.tar.gz", tag, goos, goarch)
	sum := sha256.Sum256(archive.Bytes())

	return map[string][]byte{
		"/download/" + tag + "/" + name:       archive.Bytes(),
		"/download/" + tag + "/checksums.txt": []byte(hex.EncodeToString(sum[:]) + "  " + name + "\n"),
	}
}

func shortTimeout(t *testing.T) {
	t.Helper()
	swap(t, &checkTimeout, 100*time.Millisecond)
}
