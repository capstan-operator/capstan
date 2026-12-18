package operator

import (
	"context"
	"os"
	"strings"
	"sync"
	"testing"

	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/envtest"

	"github.com/capstan-operator/capstan/crd"
	internalenvtest "github.com/capstan-operator/capstan/internal/envtest"
)

var (
	applyEnvironment    *envtest.Environment
	applyEnvironmentCfg *rest.Config
	applyEnvironmentErr error
	applyEnvironmentRun sync.Once
)

func TestMain(m *testing.M) {
	code := m.Run()
	if applyEnvironment != nil {
		_ = applyEnvironment.Stop()
	}
	os.Exit(code)
}

func startApplyEnvironment(t *testing.T) *rest.Config {
	t.Helper()
	applyEnvironmentRun.Do(func() {
		defs, err := CustomResourceDefinitions(applyOptions, crd.ConversionService{Name: "capstan", Namespace: "capstan"})
		if err != nil {
			applyEnvironmentErr = err
			return
		}
		var own []*apiextensionsv1.CustomResourceDefinition
		for _, def := range defs {
			if strings.HasSuffix(def.Name, ".apply.example.com") {
				own = append(own, def)
			}
		}
		assets, err := internalenvtest.Assets(context.Background(), internalenvtest.Options{})
		if err != nil {
			applyEnvironmentErr = err
			return
		}
		env := &envtest.Environment{CRDs: own, BinaryAssetsDirectory: assets}
		applyEnvironmentCfg, applyEnvironmentErr = env.Start()
		applyEnvironment = env
	})
	if applyEnvironmentErr != nil {
		t.Fatalf("envtest: %v", applyEnvironmentErr)
	}

	return applyEnvironmentCfg
}
