package operatortest

import (
	"context"
	"fmt"
	"sync"

	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/envtest"

	"github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/crd"
	internalenvtest "github.com/capstan-operator/capstan/internal/envtest"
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
	return internalenvtest.Assets(context.Background(), internalenvtest.Options{})
}
