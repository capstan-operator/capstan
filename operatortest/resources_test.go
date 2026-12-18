package operatortest_test

import (
	"testing"

	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/operatortest/internal/fixture"
)

func TestARegisteredResourceGetsItsListTypeNamedAfterItsKind(t *testing.T) {
	list, err := operator.Options{Resources: fixture.Resources}.Scheme().New(fixture.GroupVersion.WithKind("CacheList"))

	if _, ok := list.(*operator.List[fixture.Cache]); !ok || err != nil {
		t.Fatalf("list = %T, err = %v", list, err)
	}
}

func TestTheClusterListsAResourceThroughItsGenericListType(t *testing.T) {
	cluster := caches(t)
	cluster.Create(cache(1))

	var list operator.List[fixture.Cache]
	err := cluster.Client().List(t.Context(), &list, client.InNamespace(cluster.Namespace()))

	if err != nil || len(list.Items) != 1 || list.Items[0].Name != "sessions" {
		t.Fatalf("items = %v, err = %v", list.Items, err)
	}
}
