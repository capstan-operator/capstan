package envtest

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"time"

	"github.com/go-logr/logr"
	"github.com/spf13/afero"
	setup "sigs.k8s.io/controller-runtime/tools/setup-envtest/env"
	"sigs.k8s.io/controller-runtime/tools/setup-envtest/remote"
	"sigs.k8s.io/controller-runtime/tools/setup-envtest/store"
	"sigs.k8s.io/controller-runtime/tools/setup-envtest/versions"
)

type Options struct {
	OnDownload func(version string)
	StoreDir   string
	client     remote.Client
	fetch      func(context.Context, Options, versions.Spec) (string, error)
	wait       func(context.Context, time.Duration) error
}

const fetchAttempts = 3

var retryDelays = [fetchAttempts - 1]time.Duration{time.Second, 3 * time.Second}

func Assets(ctx context.Context, opts Options) (string, error) {
	if dir := os.Getenv("KUBEBUILDER_ASSETS"); dir != "" {
		return dir, nil
	}

	return fetchWithRetry(ctx, opts, kubernetesVersion())
}

func fetchWithRetry(ctx context.Context, opts Options, version versions.Spec) (string, error) {
	run, wait := opts.fetch, opts.wait
	if run == nil {
		run = fetch
	}
	if wait == nil {
		wait = sleep
	}

	var err error
	for attempt := range fetchAttempts {
		var dir string
		if dir, err = run(ctx, opts, version); err == nil {
			return dir, nil
		}
		if ctx.Err() != nil {
			return "", errors.Join(ctx.Err(), err)
		}
		if attempt < fetchAttempts-1 {
			if waitErr := wait(ctx, retryDelays[attempt]); waitErr != nil {
				return "", errors.Join(waitErr, err)
			}
		}
	}

	return "", fmt.Errorf("envtest binaries unavailable after %d attempts: %w", fetchAttempts, err)
}

func sleep(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func fetch(ctx context.Context, opts Options, version versions.Spec) (dir string, err error) {
	defer func() {
		if r := recover(); r != nil {
			failure, ok := r.(error)
			if !ok {
				panic(r)
			}
			err = failure
		}
	}()

	storeDir := opts.StoreDir
	if storeDir == "" {
		if storeDir, err = store.DefaultStoreDir(); err != nil {
			return "", err
		}
	}
	client := opts.client
	if client == nil {
		client = &remote.HTTPClient{Log: logr.Discard(), IndexURL: remote.DefaultIndexURL}
	}
	var out bytes.Buffer
	env := &setup.Env{
		Log:       logr.Discard(),
		Client:    client,
		VerifySum: true,
		Platform:  versions.PlatformItem{Platform: versions.Platform{OS: runtime.GOOS, Arch: runtime.GOARCH}},
		FS:        afero.Afero{Fs: afero.NewOsFs()},
		Store:     store.NewAt(storeDir),
		Out:       &out,
		Version:   version,
	}
	env.CheckCoherence()

	ctx = logr.NewContext(ctx, env.Log)
	env.EnsureBaseDirs(ctx)
	env.EnsureVersionIsSet(ctx)
	if !env.ExistsAndValid() {
		if opts.OnDownload != nil {
			opts.OnDownload(env.Version.String())
		}
		if err := download(ctx, env, storeDir); err != nil {
			return "", err
		}
	}
	env.PrintInfo(setup.PrintPath)

	dir = strings.TrimSpace(out.String())
	if dir == "" {
		return "", errors.New("setup-envtest printed no path")
	}

	return dir, nil
}

func download(ctx context.Context, env *setup.Env, storeDir string) (err error) {
	staging, err := os.MkdirTemp(storeDir, ".staging-")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(staging)) }()

	final := env.Store
	env.Store = store.NewAt(staging)
	env.Fetch(ctx)
	env.Store = final

	built, err := filepath.Glob(filepath.Join(staging, "k8s", "*"))
	if err != nil || len(built) != 1 {
		return fmt.Errorf("setup-envtest stored %d version folders, want 1: %w", len(built), err)
	}
	target := filepath.Join(storeDir, "k8s", filepath.Base(built[0]))
	if err := os.Rename(built[0], target); err != nil {
		if exists, statErr := os.Stat(target); statErr == nil && exists.IsDir() {
			return nil
		}
		return err
	}

	return nil
}

func kubernetesVersion() versions.Spec {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return versions.LatestVersion
	}

	return versionFromDeps(info.Deps)
}

func versionFromDeps(deps []*debug.Module) versions.Spec {
	for _, dep := range deps {
		if dep.Path != "k8s.io/api" {
			continue
		}
		if minor, found := strings.CutPrefix(dep.Version, "v0."); found {
			if spec, err := versions.FromExpr("1." + strings.SplitN(minor, ".", 2)[0] + ".x"); err == nil {
				return spec
			}
		}
	}

	return versions.LatestVersion
}
