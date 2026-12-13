package scopetest_test

import (
	"slices"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/operatortest"
	"github.com/capstan-operator/capstan/operatortest/scopetest/fixture"
)

func zones(t testing.TB) *operatortest.Cluster {
	t.Helper()
	opts := operator.Options{
		Name:  "zones",
		Group: fixture.GroupVersion.Group,
		Controllers: func(c *operator.Router, _ *operator.Config) {
			c.Reconcile(fixture.ReconcileZone).Owns[corev1.ConfigMap]().Watches[corev1.Namespace]()
			c.Reconcile(fixture.ReconcileGauge).Watches[corev1.ConfigMap]()
		},
	}

	return operatortest.New(t, opts)
}

func labelled(name string, labels map[string]string) *corev1.Namespace {
	return &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: name, Labels: labels}}
}

func zone(name string, selector map[string]string) *fixture.Zone {
	return &fixture.Zone{ObjectMeta: metav1.ObjectMeta{Name: name}, Spec: fixture.ZoneSpec{Selector: selector}}
}

func TestAClusterScopedSubjectOwnsObjectsInTheNamespacesItSelects(t *testing.T) {
	cluster := zones(t)
	cluster.Create(labelled("zone-owns-a", map[string]string{"zone": "owns"}))
	cluster.Create(labelled("zone-owns-b", map[string]string{"zone": "owns"}))
	cluster.Create(labelled("zone-owns-other", map[string]string{"zone": "else"}))

	cluster.Create(zone("owns", map[string]string{"zone": "owns"}))

	owner := cluster.Get[fixture.Zone]("owns")
	for _, ns := range []string{"zone-owns-a", "zone-owns-b"} {
		if m := cluster.GetIn[corev1.ConfigMap](ns, "owns"); !metav1.IsControlledBy(m, owner) {
			t.Errorf("ConfigMap in %s is not controlled by the Zone, owners = %v", ns, m.OwnerReferences)
		}
	}
	cluster.AssertMissingIn[corev1.ConfigMap]("zone-owns-other", "owns")
	cluster.AssertThat[fixture.Zone]("owns", "two namespaces in the status", func(z *fixture.Zone) bool { return z.Status.Namespaces == 2 })
	cluster.AssertCondition[fixture.Zone]("owns", "Ready", metav1.ConditionTrue)
}

func TestPruneDeletesWhatTheSubjectNoLongerAppliesAndKeepsTheRest(t *testing.T) {
	cluster := zones(t)
	cluster.Create(labelled("zone-prune-a", map[string]string{"zone": "prune"}))
	cluster.Create(labelled("zone-prune-b", map[string]string{"zone": "prune"}))
	cluster.Create(zone("prune", map[string]string{"zone": "prune"}))
	cluster.GetIn[corev1.ConfigMap]("zone-prune-a", "prune")
	cluster.GetIn[corev1.ConfigMap]("zone-prune-b", "prune")

	cluster.Update[corev1.Namespace]("zone-prune-a", func(ns *corev1.Namespace) { ns.Labels = nil })
	cluster.Update[fixture.Zone]("prune", func(z *fixture.Zone) { z.Spec.Selector = map[string]string{"zone": "prune"} })

	cluster.AssertMissingIn[corev1.ConfigMap]("zone-prune-a", "prune")
	cluster.GetIn[corev1.ConfigMap]("zone-prune-b", "prune")
}

func TestWatchesReconcilesTheClusterScopedSubjectWhenANamespaceAppears(t *testing.T) {
	cluster := zones(t)
	cluster.Create(zone("late", map[string]string{"zone": "late"}))
	cluster.AssertCondition[fixture.Zone]("late", "Ready", metav1.ConditionTrue)

	cluster.Create(labelled("zone-late-a", map[string]string{"zone": "late"}))

	cluster.GetIn[corev1.ConfigMap]("zone-late-a", "late")
}

func TestWatchesReconcilesWhenALabelOnANamespaceChanges(t *testing.T) {
	cluster := zones(t)
	cluster.Create(labelled("zone-relabel", nil))
	cluster.Create(zone("relabel", map[string]string{"zone": "relabel"}))
	cluster.AssertCondition[fixture.Zone]("relabel", "Ready", metav1.ConditionTrue)

	cluster.Update[corev1.Namespace]("zone-relabel", func(ns *corev1.Namespace) { ns.Labels = map[string]string{"zone": "relabel"} })

	cluster.GetIn[corev1.ConfigMap]("zone-relabel", "relabel")
}

func TestListReadsOnlyTheNamespaceOfANamespacedSubjectAndWatchesItsKind(t *testing.T) {
	cluster := zones(t)
	other := "zone-gauge-other"
	cluster.Create(labelled(other, nil))
	cluster.Create(&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "elsewhere", Namespace: other, Labels: map[string]string{"gauge": "meter"}}})
	cluster.Create(&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "first", Labels: map[string]string{"gauge": "meter"}}})
	cluster.Create(&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "unlabelled"}})
	cluster.Create(&fixture.Gauge{ObjectMeta: metav1.ObjectMeta{Name: "meter"}})
	cluster.AssertThat[fixture.Gauge]("meter", "the first ConfigMap", func(g *fixture.Gauge) bool { return slices.Equal(g.Status.Seen, []string{"first"}) })

	cluster.Create(&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "second", Labels: map[string]string{"gauge": "meter"}}})

	cluster.AssertThat[fixture.Gauge]("meter", "both ConfigMaps of its namespace", func(g *fixture.Gauge) bool { return slices.Equal(g.Status.Seen, []string{"first", "second"}) })
}

func TestListOfAKindThatTheBindingDoesNotDeclareFailsTheReconcile(t *testing.T) {
	opts := operator.Options{
		Name:        "undeclared",
		Group:       fixture.GroupVersion.Group,
		Controllers: func(c *operator.Router, _ *operator.Config) { c.Reconcile(fixture.ReconcileGauge) },
	}
	cluster := operatortest.New(t, opts)

	cluster.Create(&fixture.Gauge{ObjectMeta: metav1.ObjectMeta{Name: "blind"}})

	cluster.AssertCondition[fixture.Gauge]("blind", "Ready", metav1.ConditionFalse, "ListFailed")
}

func TestAHandlerListsTheObjectsGivenToTheUnitTestBySelector(t *testing.T) {
	z := zone("unit", map[string]string{"zone": "unit"})

	outcome := operatortest.Reconcile(t, fixture.ReconcileZone, z, operatortest.WithObjects(
		labelled("in-a", map[string]string{"zone": "unit"}),
		labelled("in-b", map[string]string{"zone": "unit", "extra": "yes"}),
		labelled("out", map[string]string{"zone": "else"}),
	))

	outcome.Applied[corev1.ConfigMap]("unit")
	if got := len(outcome.Result.Applied()); got != 2 {
		t.Fatalf("applied %d objects, want 2", got)
	}
}

func TestPrunedNamesTheOwnedObjectsThatTheResultNoLongerApplies(t *testing.T) {
	stale := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "unit", Namespace: "gone"}}
	kept := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "unit", Namespace: "stays"}}

	outcome := operatortest.Reconcile(t, fixture.ReconcileZone, zone("unit", map[string]string{"zone": "unit"}),
		operatortest.WithOwned(stale, kept),
		operatortest.WithObjects(labelled("stays", map[string]string{"zone": "unit"})),
	)

	if got := outcome.Pruned[corev1.ConfigMap](); !slices.Equal(got, []string{"gone/unit"}) {
		t.Fatalf("Pruned() = %v", got)
	}
}

func TestPrunedIsEmptyWhenTheResultDoesNotPrune(t *testing.T) {
	results := map[string]*operator.Result{
		"applies nothing":      operator.RequeueAfter(time.Minute),
		"keeps":                operator.Apply().Keep(),
		"is not ready":         operator.Apply().NotReady("Waiting", "not yet"),
		"detaches its objects": operator.ApplyDetached(&corev1.ConfigMap{Name: "x", Namespace: "gone"}),
	}

	for name, result := range results {
		t.Run(name, func(t *testing.T) {
			stale := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "x", Namespace: "gone"}}

			outcome := operatortest.Reconcile(t, func(*operator.Request, *fixture.Zone) *operator.Result { return result },
				zone("unit", nil), operatortest.WithOwned(stale))

			if got := outcome.Pruned[corev1.ConfigMap](); len(got) != 0 {
				t.Fatalf("Pruned() = %v", got)
			}
		})
	}
}

func TestListWithoutAReaderReturnsAnError(t *testing.T) {
	r := operator.NewRequest(zone("unit", nil))

	if _, err := r.List[corev1.Namespace](nil); err == nil {
		t.Fatal("want an error")
	}
}

func TestReadsAndWatchesGiveGetListAndWatchOnlyAndOwnsGivesWrite(t *testing.T) {
	opts := operator.Options{Controllers: func(c *operator.Router, _ *operator.Config) {
		c.Reconcile(fixture.ReconcileZone).Owns[corev1.ConfigMap]().Watches[corev1.Namespace]().Reads[corev1.Secret]()
	}}

	rules, err := operator.Rules(opts)
	if err != nil {
		t.Fatal(err)
	}

	verbs := map[string][]string{}
	for _, rule := range rules {
		for _, resource := range rule.Resources {
			verbs[rule.APIGroups[0]+"/"+resource] = rule.Verbs
		}
	}
	read := []string{"get", "list", "watch"}
	if !slices.Equal(verbs["/namespaces"], read) || !slices.Equal(verbs["/secrets"], read) {
		t.Fatalf("namespaces = %v, secrets = %v", verbs["/namespaces"], verbs["/secrets"])
	}
	if !slices.Contains(verbs["/configmaps"], "delete") {
		t.Fatalf("configmaps = %v", verbs["/configmaps"])
	}
}

func TestDeclaringAKindWithReadsAndWatchesKeepsOneDeclaration(t *testing.T) {
	var b *operator.Binding
	_, err := operator.Rules(operator.Options{Controllers: func(c *operator.Router, _ *operator.Config) {
		b = c.Reconcile(fixture.ReconcileZone).Reads[corev1.Namespace]().Watches[corev1.Namespace]()
	}})
	if err != nil {
		t.Fatal(err)
	}

	if got := len(b.ReadKinds()); got != 1 {
		t.Fatalf("ReadKinds() has %d kinds, want 1", got)
	}
}
