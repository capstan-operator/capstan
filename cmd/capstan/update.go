package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"time"

	"golang.org/x/mod/semver"

	"github.com/capstan-operator/capstan/console"
	"github.com/capstan-operator/capstan/internal/ui"
)

const (
	skipUpdateCheckEnv = "CAPSTAN_NO_UPDATE_CHECK"
	cacheTTL           = 24 * time.Hour
)

var (
	releasesURL  = "https://github.com/capstan-operator/capstan/releases"
	checkTimeout = time.Second
	cacheDir     = os.UserCacheDir
	now          = time.Now
)

type updateCache struct {
	Latest    string    `json:"latest"`
	CheckedAt time.Time `json:"checkedAt"`
}

func offerUpdate(c *console.Console, interactive bool, update func() int) bool {
	current := installedVersion()
	if !semver.IsValid(current) || os.Getenv(skipUpdateCheckEnv) != "" || automated(os.Getenv) {
		return false
	}
	latest, ok := knownLatest()
	if !ok || semver.Compare(latest, current) <= 0 {
		return false
	}
	var own *ui.Rail
	if ui.Current() == nil {
		own = ui.StartRail(c)
	}
	ui.Warnf(c, "Update available: %s -> %s. Run \"capstan self-update\".", current, latest)
	if !interactive {
		own.Close()
		return false
	}
	yes, err := ui.Confirm(context.Background(), c, "Update now?", false)
	own.Close()

	return err == nil && yes && update() == 0
}

func knownLatest() (string, bool) {
	file, err := cacheFile()
	if err != nil {
		return "", false
	}
	cached := readCache(file)
	if now().Sub(cached.CheckedAt) < cacheTTL {
		return cached.Latest, semver.IsValid(cached.Latest)
	}

	ctx, cancel := context.WithTimeout(context.Background(), checkTimeout)
	defer cancel()
	answer := make(chan string, 1)
	go func() {
		tag, err := latestTag(ctx, releasesURL)
		if err != nil {
			tag = ""
		}
		answer <- tag
	}()

	select {
	case tag := <-answer:
		if tag == "" {
			writeCache(file, updateCache{Latest: cached.Latest, CheckedAt: now()})

			return "", false
		}
		writeCache(file, updateCache{Latest: tag, CheckedAt: now()})

		return tag, true
	case <-ctx.Done():
		writeCache(file, updateCache{Latest: cached.Latest, CheckedAt: now()})

		return "", false
	}
}

func latestTag(ctx context.Context, base string) (string, error) {
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/latest", nil)
	if err != nil {
		return "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	location, err := resp.Location()
	if err != nil {
		return "", fmt.Errorf("no release found: %w", err)
	}
	tag := path.Base(location.Path)
	if !semver.IsValid(tag) {
		return "", errors.New("latest release has no version tag")
	}

	return tag, nil
}

func cacheFile() (string, error) {
	dir, err := cacheDir()
	if err != nil {
		return "", err
	}

	return filepath.Join(dir, "capstan", "latest.json"), nil
}

func readCache(file string) updateCache {
	var cached updateCache
	if data, err := os.ReadFile(file); err == nil {
		_ = json.Unmarshal(data, &cached)
	}

	return cached
}

func writeCache(file string, cached updateCache) {
	data, err := json.Marshal(cached)
	if err != nil || os.MkdirAll(filepath.Dir(file), 0o755) != nil {
		return
	}
	_ = os.WriteFile(file, data, 0o644)
}
