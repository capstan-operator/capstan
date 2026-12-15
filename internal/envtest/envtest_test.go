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
	"testing"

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
