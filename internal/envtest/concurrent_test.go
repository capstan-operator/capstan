package envtest

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"sigs.k8s.io/controller-runtime/tools/setup-envtest/remote"
	"sigs.k8s.io/controller-runtime/tools/setup-envtest/versions"
)

const (
	storeDirVariable = "CAPSTAN_ENVTEST_TEST_STORE"
	concreteVersion  = "1.35.2"
)

type scriptClient struct{ archive []byte }

func newScriptClient(t *testing.T) *scriptClient {
	t.Helper()
	script := "#!/bin/sh\nexit 0\n" + strings.Repeat("# padding padding padding padding padding padding\n", 400_000)
	var archive bytes.Buffer
	gz := gzip.NewWriter(&archive)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: "kubebuilder/bin/etcd", Mode: 0o755, Size: int64(len(script)), Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write([]byte(script)); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}

	return &scriptClient{archive: archive.Bytes()}
}

var _ remote.Client = (*scriptClient)(nil)

func (c *scriptClient) ListVersions(context.Context) ([]versions.Set, error) { return nil, nil }

func (c *scriptClient) GetVersion(_ context.Context, _ versions.Concrete, _ versions.PlatformItem, out io.Writer) error {
	_, err := out.Write(c.archive)

	return err
}

func (c *scriptClient) FetchSum(context.Context, versions.Concrete, *versions.PlatformItem) error {
	return nil
}

func assetsAndRun(client remote.Client, storeDir string) error {
	spec, _ := versions.FromExpr(concreteVersion)
	dir, err := fetch(context.Background(), Options{StoreDir: storeDir, client: client}, spec)
	if err != nil {
		return err
	}

	return exec.Command(filepath.Join(dir, "etcd")).Run()
}

func TestParallelProcessesNeverRunAHalfWrittenBinary(t *testing.T) {
	if storeDir := os.Getenv(storeDirVariable); storeDir != "" {
		if err := assetsAndRun(newScriptClient(t), storeDir); err != nil {
			t.Fatal(err)
		}

		return
	}

	t.Setenv("KUBEBUILDER_ASSETS", "")
	storeDir := t.TempDir()
	const processes = 8
	outputs := make([][]byte, processes)
	errs := make([]error, processes)
	var wg sync.WaitGroup
	for i := range processes {
		wg.Go(func() {
			cmd := exec.Command(os.Args[0], "-test.run=^TestParallelProcessesNeverRunAHalfWrittenBinary$")
			cmd.Env = append(os.Environ(), storeDirVariable+"="+storeDir)
			outputs[i], errs[i] = cmd.CombinedOutput()
		})
	}
	wg.Wait()

	for i := range processes {
		if errs[i] != nil {
			t.Errorf("process %d: %v\n%s", i, errs[i], outputs[i])
		}
	}
	leftovers, _ := filepath.Glob(filepath.Join(storeDir, ".staging-*"))
	if len(leftovers) != 0 {
		t.Errorf("staging folders left behind: %v", leftovers)
	}
}
