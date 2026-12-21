package reads

import (
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/cluster"

	operator "github.com/capstan-operator/capstan"
)

func Reconcile(r *operator.Request, cfg *rest.Config, cl cluster.Cluster) *operator.Result {
	_, _ = client.New(cfg, client.Options{}) // want `capstan/reads: client.New in a handler: read with r.Get or r.List instead`
	_, _ = kubernetes.NewForConfig(cfg)      // want `capstan/reads: kubernetes.NewForConfig in a handler: read with r.Get or r.List instead`
	_ = cl.GetAPIReader()                    // want `capstan/reads: cl.GetAPIReader in a handler: read with r.Get or r.List instead`

	return operator.Apply()
}

func Connect(cfg *rest.Config) (client.Client, error) {
	return client.New(cfg, client.Options{})
}
