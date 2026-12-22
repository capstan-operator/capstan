package operatortest_test

import (
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	schedulingv1 "k8s.io/api/scheduling/v1"
	"slices"

	"github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/operatortest"
)

func inNamespace() *corev1.ConfigMap {
	return &corev1.ConfigMap{Name: "sessions", Namespace: "tenant"}
}

func TestAnObjectSentToAMemberWithoutANameOrNamespaceGetsTheOnesOfTheSubject(t *testing.T) {
	outcome := operatortest.Reconcile(t, func(*operator.Request, *corev1.ConfigMap) *operator.Result {
		return operator.To("eu-1", &corev1.Service{})
	}, inNamespace())

	svc := outcome.AppliedTo[corev1.Service]("eu-1", "sessions")
	if svc.Namespace != "tenant" || len(svc.Labels) == 0 {
		t.Fatalf("namespace = %q, labels = %v", svc.Namespace, svc.Labels)
	}
}

func TestPrunedKeepsThePatchedObjects(t *testing.T) {
	outcome := operatortest.Reconcile(t, func(*operator.Request, *corev1.ConfigMap) *operator.Result {
		return operator.Apply().Patch(&appsv1.StatefulSet{Name: "patched"})
	}, inNamespace(), operatortest.WithOwned(
		&appsv1.StatefulSet{Name: "patched"},
		&appsv1.StatefulSet{Name: "stale"},
	))

	if got := outcome.Pruned[appsv1.StatefulSet](); !slices.Equal(got, []string{"tenant/stale"}) {
		t.Fatalf("pruned = %v, want [tenant/stale]", got)
	}
}

func TestAnOwnedObjectWithoutANamespaceIsPrunedInTheNamespaceOfTheSubject(t *testing.T) {
	outcome := operatortest.Reconcile(t, func(*operator.Request, *corev1.ConfigMap) *operator.Result {
		return operator.Apply(&appsv1.StatefulSet{Name: "kept"})
	}, inNamespace(), operatortest.WithOwned(&appsv1.StatefulSet{Name: "kept"}, &appsv1.StatefulSet{Name: "stale"}))

	if got := outcome.Pruned[appsv1.StatefulSet](); !slices.Equal(got, []string{"tenant/stale"}) {
		t.Fatalf("pruned = %v, want [tenant/stale]", got)
	}
}

func TestAClusterScopedOwnedKindOfTheProductionTableKeepsNoNamespace(t *testing.T) {
	outcome := operatortest.Reconcile(t, func(*operator.Request, *corev1.ConfigMap) *operator.Result {
		return operator.Apply(&schedulingv1.PriorityClass{Name: "kept"}, &rbacv1.ClusterRole{Name: "role"})
	}, inNamespace(), operatortest.WithOwned(&schedulingv1.PriorityClass{Name: "stale"}))

	if got := outcome.Pruned[schedulingv1.PriorityClass](); !slices.Equal(got, []string{"/stale"}) {
		t.Fatalf("pruned = %v, want [/stale]", got)
	}
	if ns := outcome.Applied[schedulingv1.PriorityClass]("kept").Namespace; ns != "" {
		t.Fatalf("PriorityClass namespace = %q, want none", ns)
	}
}

func TestAnObjectSentToAMemberOfANamespacedSubjectWithoutANamespaceIsNotRefusedAsClusterScoped(t *testing.T) {
	outcome := operatortest.Reconcile(t, func(*operator.Request, *corev1.ConfigMap) *operator.Result {
		return operator.To("eu-1", &corev1.Service{})
	}, &corev1.ConfigMap{Name: "sessions"})

	if svc := outcome.AppliedTo[corev1.Service]("eu-1", "sessions"); svc == nil {
		t.Fatal("the Service was not sent to eu-1")
	}
}
