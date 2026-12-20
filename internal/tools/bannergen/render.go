package main

import (
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

//go:embed page.html
var page string

type renderSize struct {
	Cols int     `json:"cols"`
	Rows int     `json:"rows"`
	CX   float64 `json:"cx"`
	CY   float64 `json:"cy"`
}

type renderConfig struct {
	Sizes  []renderSize `json:"sizes"`
	Frames int          `json:"frames"`
	Start  float64      `json:"start"`
	Step   float64      `json:"step"`
}

func render(ctx context.Context, chrome, shader, dir string, config renderConfig) error {
	encoded, err := json.Marshal(config)
	if err != nil {
		return err
	}
	html := strings.NewReplacer("{{CONFIG}}", string(encoded), "{{SHADER}}", shader).Replace(page)

	finished := make(chan error, 1)
	finish := func(err error) {
		select {
		case finished <- err:
		default:
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, html)
	})
	mux.HandleFunc("/frame", func(w http.ResponseWriter, r *http.Request) {
		if err := saveFrame(dir, r); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			finish(err)

			return
		}
	})
	mux.HandleFunc("/done", func(http.ResponseWriter, *http.Request) { finish(nil) })
	mux.HandleFunc("/fail", func(_ http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		finish(fmt.Errorf("page failed: %s", body))
	})
	server := httptest.NewServer(mux)
	defer server.Close()

	profile, err := os.MkdirTemp("", "bannergen-chrome-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(profile) }()

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(runCtx, chrome,
		"--headless=new",
		"--no-first-run",
		"--user-data-dir="+profile,
		"--ignore-gpu-blocklist",
		"--enable-unsafe-swiftshader",
		"--remote-debugging-port=0",
		server.URL,
	)
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		return err
	}
	exited := make(chan struct{})
	go func() {
		err := cmd.Wait()
		if runCtx.Err() == nil {
			finish(fmt.Errorf("chrome exited before the page finished: %w", err))
		}
		close(exited)
	}()
	defer func() { cancel(); <-exited }()

	select {
	case err := <-finished:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func saveFrame(dir string, r *http.Request) error {
	query := r.URL.Query()
	cols, err := strconv.Atoi(query.Get("cols"))
	if err != nil {
		return err
	}
	frame, err := strconv.Atoi(query.Get("frame"))
	if err != nil {
		return err
	}
	kind := query.Get("kind")
	if kind != "scene" && kind != "mask" {
		return errors.New("unknown kind " + kind)
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return err
	}
	png, err := base64.StdEncoding.DecodeString(string(body))
	if err != nil {
		return err
	}
	folder := filepath.Join(dir, strconv.Itoa(cols))
	if err := os.MkdirAll(folder, 0o755); err != nil {
		return err
	}

	return os.WriteFile(filepath.Join(folder, fmt.Sprintf("%s-%02d.png", kind, frame)), png, 0o644)
}
