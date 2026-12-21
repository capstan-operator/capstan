package operatortest_test

import (
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"

	"github.com/capstan-operator/capstan/operatortest"
)

func TestAnOptionOnlyAReconcileReadsIsNotAccepted(t *testing.T) {
	secret := &corev1.Secret{Name: "pull"}
	reconcileOnly := map[string]any{
		"WithOwned":         operatortest.WithOwned(secret),
		"WithObjects":       operatortest.WithObjects(secret),
		"WithMemberObjects": operatortest.WithMemberObjects("eu-1", secret),
		"WithIndex":         operatortest.WithIndex[corev1.Secret]("by-name", func(*corev1.Secret) []string { return nil }),
	}

	for name, option := range reconcileOnly {
		if _, accepted := option.(operatortest.Option); accepted {
			t.Errorf("operatortest.New accepts %s, and ignores it", name)
		}
	}
}

func TestAnOptionOnlyAClusterReadsIsNotAcceptedByAReconcile(t *testing.T) {
	clusterOnly := map[string]any{
		"Timeout":            operatortest.Timeout(time.Second),
		"WithMember":         operatortest.WithMember("eu-1"),
		"WithExtraNamespace": operatortest.WithExtraNamespace(),
	}

	for name, option := range clusterOnly {
		if _, accepted := option.(operatortest.ReconcileOption); accepted {
			t.Errorf("operatortest.Reconcile accepts %s, and ignores it", name)
		}
		if _, accepted := option.(operatortest.Option); !accepted {
			t.Errorf("operatortest.New rejects %s", name)
		}
	}
}
