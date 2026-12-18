package operatortest_test

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"

	"github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/operatortest"
	"github.com/capstan-operator/capstan/operatortest/internal/fixture"
)

func kubeconfigFor(t *testing.T, cfg *rest.Config) string {
	t.Helper()
	config := clientcmdapi.NewConfig()
	config.Clusters["envtest"] = &clientcmdapi.Cluster{Server: cfg.Host, CertificateAuthorityData: cfg.CAData}
	config.AuthInfos["admin"] = &clientcmdapi.AuthInfo{ClientCertificateData: cfg.CertData, ClientKeyData: cfg.KeyData}
	config.Contexts["envtest"] = &clientcmdapi.Context{Cluster: "envtest", AuthInfo: "admin"}
	config.CurrentContext = "envtest"

	path := filepath.Join(t.TempDir(), "kubeconfig")
	if err := clientcmd.WriteToFile(*config, path); err != nil {
		t.Fatal(err)
	}

	return path
}

func TestTheRunCommandReconcilesAgainstTheKubeconfigAndStopsCleanlyOnCancel(t *testing.T) {
	cluster := operatortest.New(t, operator.Options{Resources: fixture.Resources, Name: "caches"})
	t.Setenv("KUBECONFIG", kubeconfigFor(t, cluster.RESTConfig()))

	opts := operator.Options{
		Resources: fixture.Resources,
		Name:      "caches",
		Controllers: func(c *operator.Router, _ *operator.Config) {
			c.Reconcile(fixture.Reconcile).Owns[appsv1.StatefulSet]()
		},
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	exit := make(chan int, 1)
	var stderr bytes.Buffer
	go func() {
		exit <- operator.Execute(operator.Local(ctx), opts, []string{"run"}, strings.NewReader(""), &bytes.Buffer{}, &stderr)
	}()

	cluster.Create(cache(1))
	cluster.AssertExists[appsv1.StatefulSet]("sessions")
	cancel()

	select {
	case code := <-exit:
		if code != 0 {
			t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the run command did not stop after the context ended")
	}
}
