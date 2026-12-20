package operatortest_test

import (
	"fmt"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/crd"
	"github.com/capstan-operator/capstan/operatortest"
	"github.com/capstan-operator/capstan/operatortest/internal/fixture"
)

func gadgetOptions(handler func(*operator.Request, *fixture.Cache) *operator.Result) operator.Options {
	return operator.Options{
		Resources: fixture.Resources,
		Requires:  fixture.Required,
		Name:      "caches",
		Group:     fixture.GroupVersion.Group,
		Controllers: func(c *operator.Router, _ *operator.Config) {
			c.Reconcile(handler).Owns[fixture.Gadget]()
		},
	}
}

func gadgetsPerReplica(_ *operator.Request, cache *fixture.Cache) *operator.Result {
	var gadgets []client.Object
	for i := range cache.Spec.Replicas {
		gadgets = append(gadgets, &fixture.Gadget{Name: fmt.Sprintf("gadget-%d", i), Spec: fixture.GadgetSpec{Size: 1}})
	}

	return operator.Apply(gadgets...).Ready("Synced", "gadgets applied")
}

func TestARequiredKindProducesNoCustomResourceDefinition(t *testing.T) {
	defs, err := operator.CustomResourceDefinitions(gadgetOptions(gadgetsPerReplica), crd.ConversionService{Name: "caches", Namespace: "caches"})
	if err != nil {
		t.Fatal(err)
	}

	plain, err := operator.CustomResourceDefinitions(operator.Options{Resources: fixture.Resources}, crd.ConversionService{Name: "caches", Namespace: "caches"})
	if err != nil {
		t.Fatal(err)
	}
	if len(defs) != len(plain) {
		t.Fatalf("%d CRDs, want the %d of fixture.Resources", len(defs), len(plain))
	}
	for _, d := range defs {
		if d.Spec.Group == fixture.GadgetGroupVersion.Group {
			t.Fatalf("CRD %s was generated for a required kind", d.Name)
		}
	}
}

func TestOwnsOfARequiredKindGrantsEveryVerbOnItsResource(t *testing.T) {
	rules, err := operator.Rules(gadgetOptions(gadgetsPerReplica))
	if err != nil {
		t.Fatal(err)
	}

	want := []string{"create", "delete", "get", "list", "patch", "update", "watch"}
	got := ruleFor(rules, fixture.GadgetGroupVersion.Group, "gadgets")
	if got == nil || !cmp.Equal(got.Verbs, want, cmpopts.SortSlices(func(a, b string) bool { return a < b })) {
		t.Fatalf("gadgets rule = %+v", got)
	}
}

func TestAReconcileAppliesAndPrunesARequiredKindWithoutACluster(t *testing.T) {
	stale := &fixture.Gadget{Name: "gadget-9"}
	kept := &fixture.Gadget{Name: "gadget-0"}

	outcome := operatortest.Reconcile(t, gadgetsPerReplica, cache(2), operatortest.WithOwned(stale, kept))

	if outcome.Applied[fixture.Gadget]("gadget-1") == nil {
		t.Fatal("gadget-1 was not applied")
	}
	if got := outcome.Pruned[fixture.Gadget](); len(got) != 1 || got[0] != "/gadget-9" {
		t.Fatalf("pruned = %v, want only gadget-9", got)
	}
}

func TestAClusterAppliesARequiredKindAndPrunesTheOneNoLongerApplied(t *testing.T) {
	cluster := operatortest.New(t, gadgetOptions(gadgetsPerReplica))

	cluster.Create(cache(2))

	cluster.AssertExists[fixture.Gadget]("gadget-1")
	owner := cluster.Get[fixture.Cache]("sessions")
	gadget := cluster.Get[fixture.Gadget]("gadget-0")
	if len(gadget.OwnerReferences) != 1 || gadget.OwnerReferences[0].UID != owner.UID {
		t.Fatalf("owner references = %+v", gadget.OwnerReferences)
	}

	cluster.Update[fixture.Cache]("sessions", func(s *fixture.Cache) { s.Spec.Replicas = 1 })

	cluster.AssertMissing[fixture.Gadget]("gadget-1")
	cluster.AssertExists[fixture.Gadget]("gadget-0")
}

func TestAClusterInstallsARequiredKindOfAProtectedGroupAndAppliesIt(t *testing.T) {
	opts := gadgetOptions(gadgetsPerReplica)
	opts.Requires = append(opts.Requires, fixture.RequiredRoutes...)
	cluster := operatortest.New(t, opts)

	cluster.Create(&fixture.TLSRoute{Name: "api", Spec: fixture.TLSRouteSpec{Hostname: "api.example.com"}})

	if got := cluster.Get[fixture.TLSRoute]("api").Spec.Hostname; got != "api.example.com" {
		t.Fatalf("hostname = %q", got)
	}
}

func TestAClusterReadsAClusterScopedRequiredKind(t *testing.T) {
	handler := func(r *operator.Request, cache *fixture.Cache) *operator.Result {
		region, err := r.Require[fixture.Region]("eu")
		if err != nil {
			return operator.Fail(err)
		}
		cache.Status.Seen = region.Spec.Zone

		return operator.Apply()
	}
	cluster := operatortest.New(t, operator.Options{
		Resources: fixture.Resources,
		Requires:  fixture.RequiredRegions,
		Name:      "caches",
		Group:     fixture.GroupVersion.Group,
		Controllers: func(c *operator.Router, _ *operator.Config) {
			c.Reconcile(handler).Reads[fixture.Region]()
		},
	})
	cluster.Create(&fixture.Region{Name: "eu", Spec: fixture.RegionSpec{Zone: "paris"}})

	cluster.Create(cache(1))

	cluster.AssertThat[fixture.Cache]("sessions", "the zone of the region", func(c *fixture.Cache) bool { return c.Status.Seen == "paris" })
}
