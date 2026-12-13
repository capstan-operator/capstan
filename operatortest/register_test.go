package operatortest_test

import (
	"testing"

	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/operatortest/internal/fixture"
)

func TestARegisteredResourceGetsItsListTypeNamedAfterItsKind(t *testing.T) {
	list, err := operator.Scheme().New(fixture.GroupVersion.WithKind("CacheList"))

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

type stray struct{ operator.Resource }

func (s *stray) DeepCopyObject() runtime.Object { c := *s; return &c }

func TestRegisterRefusesAResourceWhoseDeepCopyObjectDoesNotUseCopy(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("no panic")
		}
	}()

	operator.Register(schema.GroupVersion{Group: "stray.example.com", Version: "v1"}, &stray{})
}

func TestARefusedResourceIsNotLeftInTheRegistry(t *testing.T) {
	func() {
		defer func() { _ = recover() }()
		operator.Register(schema.GroupVersion{Group: "stray.example.com", Version: "v1"}, &stray{})
	}()

	for _, custom := range operator.CustomTypes() {
		if _, isStray := custom.Object.(*stray); isStray {
			t.Fatal("the refused resource is registered")
		}
	}
}
