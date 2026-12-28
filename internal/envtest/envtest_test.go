package envtest

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"
	"time"

	"sigs.k8s.io/controller-runtime/tools/setup-envtest/versions"
)

type failingClient struct{ calls int }

func (c *failingClient) ListVersions(context.Context) ([]versions.Set, error) {
	c.calls++
	return nil, errors.New("offline")
}

func (c *failingClient) GetVersion(context.Context, versions.Concrete, versions.PlatformItem, io.Writer) error {
	c.calls++
	return errors.New("offline")
}

func (c *failingClient) FetchSum(context.Context, versions.Concrete, *versions.PlatformItem) error {
	c.calls++
	return errors.New("offline")
}

func TestKubebuilderAssetsWinsWithoutTouchingTheNetwork(t *testing.T) {
	t.Setenv("KUBEBUILDER_ASSETS", "/opt/envtest")
	client := &failingClient{}

	dir, err := Assets(t.Context(), Options{StoreDir: t.TempDir(), client: client, OnDownload: func(string) { t.Error("download announced") }})
	if err != nil {
		t.Fatal(err)
	}
	if dir != "/opt/envtest" || client.calls != 0 {
		t.Fatalf("dir %q, network calls %d", dir, client.calls)
	}
}

func TestAnInstalledVersionIsUsedWithoutAnnouncingADownload(t *testing.T) {
	t.Setenv("KUBEBUILDER_ASSETS", "")
	storeDir := t.TempDir()
	installed := filepath.Join(storeDir, "k8s", fmt.Sprintf("1.35.0-%s-%s", runtime.GOOS, runtime.GOARCH))
	if err := os.MkdirAll(installed, 0o755); err != nil {
		t.Fatal(err)
	}
	client := &failingClient{}
	spec, _ := versions.FromExpr("1.35.x")

	dir, err := fetch(t.Context(), Options{StoreDir: storeDir, client: client, OnDownload: func(string) { t.Error("download announced") }}, spec)
	if err != nil {
		t.Fatal(err)
	}
	if dir != installed || client.calls != 0 {
		t.Fatalf("dir %q, network calls %d", dir, client.calls)
	}
}

func TestAMissingVersionIsAnnouncedBeforeTheDownloadStarts(t *testing.T) {
	t.Setenv("KUBEBUILDER_ASSETS", "")
	spec, _ := versions.FromExpr("1.35.2")
	var announced []string

	_, err := fetch(t.Context(), Options{StoreDir: t.TempDir(), client: &failingClient{}, OnDownload: func(v string) { announced = append(announced, v) }}, spec)
	if err == nil {
		t.Fatal("expected the offline client to fail the download")
	}
	if len(announced) != 1 || announced[0] != "1.35.2" {
		t.Fatalf("announced %v", announced)
	}
}

func TestTheKubernetesMinorFollowsTheApiModuleVersionInGoMod(t *testing.T) {
	deps := []*debug.Module{{Path: "k8s.io/client-go", Version: "v0.30.1"}, {Path: "k8s.io/api", Version: "v0.35.2"}}

	if got := versionFromDeps(deps).String(); got != "1.35.*" {
		t.Fatalf("got %s", got)
	}
}

func TestTheLatestKubernetesIsUsedWhenGoModHasNoApiModule(t *testing.T) {
	if got := versionFromDeps(nil); got.String() != versions.LatestVersion.String() {
		t.Fatalf("got %s", got)
	}
}

func noWait(context.Context, time.Duration) error { return nil }

func TestADownloadThatFailsOnceIsRetriedAndSucceeds(t *testing.T) {
	t.Setenv("KUBEBUILDER_ASSETS", "")
	calls := 0
	opts := Options{wait: noWait, fetch: func(context.Context, Options, versions.Spec) (string, error) {
		calls++
		if calls == 1 {
			return "", errors.New(`unable to get index -- got status "503 Service Unavailable"`)
		}
		return "/opt/envtest", nil
	}}

	dir, err := Assets(t.Context(), opts)
	if err != nil {
		t.Fatal(err)
	}
	if dir != "/opt/envtest" || calls != 2 {
		t.Fatalf("dir %q, calls %d", dir, calls)
	}
}

func TestADownloadThatAlwaysFailsGivesUpAfterThreeAttempts(t *testing.T) {
	t.Setenv("KUBEBUILDER_ASSETS", "")
	client := &failingClient{}
	var waits []time.Duration
	wait := func(_ context.Context, d time.Duration) error { waits = append(waits, d); return nil }

	_, err := Assets(t.Context(), Options{StoreDir: t.TempDir(), client: client, wait: wait})
	if err == nil || !strings.Contains(err.Error(), "after 3 attempts") || !strings.Contains(err.Error(), "offline") {
		t.Fatalf("error %v", err)
	}
	if client.calls != 3 {
		t.Fatalf("index calls %d", client.calls)
	}
	if len(waits) != 2 || waits[0] >= waits[1] {
		t.Fatalf("waits %v", waits)
	}
}

func TestACancelledContextStopsTheRetries(t *testing.T) {
	t.Setenv("KUBEBUILDER_ASSETS", "")
	ctx, cancel := context.WithCancel(t.Context())
	calls := 0
	opts := Options{fetch: func(context.Context, Options, versions.Spec) (string, error) {
		calls++
		cancel()
		return "", errors.New("offline")
	}}

	_, err := Assets(ctx, opts)
	if !errors.Is(err, context.Canceled) || calls != 1 {
		t.Fatalf("error %v, calls %d", err, calls)
	}
}
