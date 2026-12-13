package operatortest

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"

	"github.com/go-logr/logr"
	"github.com/spf13/afero"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	setup "sigs.k8s.io/controller-runtime/tools/setup-envtest/env"
	"sigs.k8s.io/controller-runtime/tools/setup-envtest/remote"
	"sigs.k8s.io/controller-runtime/tools/setup-envtest/store"
	"sigs.k8s.io/controller-runtime/tools/setup-envtest/versions"
	"sigs.k8s.io/controller-runtime/tools/setup-envtest/workflows"

	"github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/crd"
)

type environment struct {
	cfg      *rest.Config
	listener operator.WebhookListener
	caData   []byte
}

var sharedEnvironment = sync.OnceValues(startEnvironment)

func startEnvironment() (environment, error) {
	crds, err := operator.CustomResourceDefinitions(crd.ConversionService{Name: "operator", Namespace: "operator"})
	if err != nil {
		return environment{}, err
	}
	assets, err := assetsDirectory()
	if err != nil {
		return environment{}, fmt.Errorf("envtest binaries: %w", err)
	}

	env := &envtest.Environment{
		CRDs:                  crds,
		BinaryAssetsDirectory: assets,
		WebhookInstallOptions: envtest.WebhookInstallOptions{IgnoreSchemeConvertible: true},
	}
	cfg, err := env.Start()
	if err != nil {
		return environment{}, fmt.Errorf("start envtest: %w", err)
	}
	options := env.WebhookInstallOptions
	stopWithTheTestBinary(env.ControlPlane.APIServer.CertDir, env.ControlPlane.Etcd.DataDir, options.LocalServingCertDir)

	return environment{
		cfg:      cfg,
		listener: operator.WebhookListener{Host: options.LocalServingHost, Port: options.LocalServingPort, CertDir: options.LocalServingCertDir},
		caData:   options.LocalServingCAData,
	}, nil
}

func assetsDirectory() (string, error) {
	if dir := os.Getenv("KUBEBUILDER_ASSETS"); dir != "" {
		return dir, nil
	}

	return fetchAssets()
}

func fetchAssets() (dir string, err error) {
	defer func() {
		if r := recover(); r != nil {
			failure, ok := r.(error)
			if !ok {
				panic(r)
			}
			err = failure
		}
	}()

	storeDir, err := store.DefaultStoreDir()
	if err != nil {
		return "", err
	}
	var out bytes.Buffer
	env := &setup.Env{
		Log:       logr.Discard(),
		Client:    &remote.HTTPClient{Log: logr.Discard(), IndexURL: remote.DefaultIndexURL},
		VerifySum: true,
		Platform:  versions.PlatformItem{Platform: versions.Platform{OS: runtime.GOOS, Arch: runtime.GOARCH}},
		FS:        afero.Afero{Fs: afero.NewOsFs()},
		Store:     store.NewAt(storeDir),
		Out:       &out,
		Version:   kubernetesVersion(),
	}
	env.CheckCoherence()
	workflows.Use{PrintFormat: setup.PrintPath}.Do(env)

	dir = strings.TrimSpace(out.String())
	if dir == "" {
		return "", errors.New("setup-envtest printed no path")
	}

	return dir, nil
}

func kubernetesVersion() versions.Spec {
	info, ok := debug.ReadBuildInfo()
	if ok {
		for _, dep := range info.Deps {
			if dep.Path != "k8s.io/api" {
				continue
			}
			if minor, found := strings.CutPrefix(dep.Version, "v0."); found {
				if spec, err := versions.FromExpr("1." + strings.SplitN(minor, ".", 2)[0] + ".x"); err == nil {
					return spec
				}
			}
		}
	}

	return versions.LatestVersion
}
