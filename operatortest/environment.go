package operatortest

import (
	"context"
	"fmt"
	"strings"
	"sync"

	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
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
	webhooks envtest.WebhookInstallOptions
}

var (
	sharedEnvironment = sync.OnceValues(startEnvironment)
	crdInstall        sync.Mutex
	webhookListener   sync.Mutex
)

func startEnvironment() (environment, error) {
	assets, err := assetsDirectory()
	if err != nil {
		return environment{}, fmt.Errorf("envtest binaries: %w", err)
	}

	env := &envtest.Environment{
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
		webhooks: options,
	}, nil
}

func (e environment) installCRDs(opts operator.Options) error {
	crds, err := operator.CustomResourceDefinitions(opts, crd.ConversionService{Name: "operator", Namespace: "operator"})
	if err != nil {
		return err
	}
	required, err := requiredDefinitions(opts.RequiredTypes())
	if err != nil {
		return err
	}
	crds = append(crds, required...)
	if len(crds) == 0 {
		return nil
	}
	crdInstall.Lock()
	defer crdInstall.Unlock()
	_, err = envtest.InstallCRDs(e.cfg, envtest.CRDInstallOptions{CRDs: crds, WebhookOptions: e.webhooks})

	return err
}

func assetsDirectory() (string, error) {
	return internalenvtest.Assets(context.Background(), internalenvtest.Options{})
}

const (
	approvedAnnotation = "api-approved.kubernetes.io"
	unapprovedValue    = "https://github.com/kubernetes/enhancements/pull/1111"
)

func protectedGroup(group string) bool {
	for _, domain := range []string{"k8s.io", "kubernetes.io"} {
		if group == domain || strings.HasSuffix(group, "."+domain) {
			return true
		}
	}

	return false
}

func requiredDefinitions(types []operator.CustomType) ([]*apiextensionsv1.CustomResourceDefinition, error) {
	var defs []*apiextensionsv1.CustomResourceDefinition
	for _, t := range types {
		def, err := crd.For(t.GroupVersion, t.Object)
		if err != nil {
			return nil, err
		}
		if protectedGroup(def.Spec.Group) {
			if def.Annotations == nil {
				def.Annotations = map[string]string{}
			}
			def.Annotations[approvedAnnotation] = unapprovedValue
		}
		defs = append(defs, def)
	}

	return crd.Merge(defs, crd.ConversionService{})
}
