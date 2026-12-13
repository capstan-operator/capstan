package operator

import (
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

func secretNamed(namespace, name string) *corev1.Secret {
	return &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name}}
}

func subjectsOf(requests []reconcile.Request) []string {
	names := make([]string, len(requests))
	for i, r := range requests {
		names[i] = r.Name
	}

	return names
}

func TestAChangeReachesOnlyTheSubjectsThatReadTheObject(t *testing.T) {
	tracker := newReadTracker()
	for _, subject := range []string{"alpha", "beta"} {
		run := tracker.begin(types.NamespacedName{Namespace: "ns", Name: subject})
		run.get(&corev1.Secret{}, "ns", "creds-"+subject)
		run.finish()
	}

	got := subjectsOf(tracker.readersOf(secretNamed("ns", "creds-alpha")))

	if len(got) != 1 || got[0] != "alpha" {
		t.Fatalf("readers = %v, want [alpha]", got)
	}
}

func TestARunReplacesWhatTheSubjectReadBefore(t *testing.T) {
	tracker := newReadTracker()
	subject := types.NamespacedName{Namespace: "ns", Name: "alpha"}
	first := tracker.begin(subject)
	first.get(&corev1.Secret{}, "ns", "old")
	first.finish()

	second := tracker.begin(subject)
	second.get(&corev1.Secret{}, "ns", "new")
	second.finish()

	if got := tracker.readersOf(secretNamed("ns", "old")); len(got) != 0 {
		t.Fatalf("readers of the old secret = %v, want none", got)
	}
	if got := tracker.readersOf(secretNamed("ns", "new")); len(got) != 1 {
		t.Fatalf("readers of the new secret = %v, want one", got)
	}
}

func TestADroppedSubjectIsReadByNoOne(t *testing.T) {
	tracker := newReadTracker()
	subject := types.NamespacedName{Namespace: "ns", Name: "alpha"}
	run := tracker.begin(subject)
	run.get(&corev1.Secret{}, "ns", "creds")
	run.list(&corev1.ConfigMap{}, "ns")
	run.finish()

	tracker.drop(subject)

	if got := tracker.readersOf(secretNamed("ns", "creds")); len(got) != 0 {
		t.Fatalf("readers = %v, want none", got)
	}
	if got := tracker.readersOf(&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: "ns", Name: "any"}}); len(got) != 0 {
		t.Fatalf("list readers = %v, want none", got)
	}
}

func TestAReadThatIsStillRunningAlreadyCountsBeforeTheRunFinishes(t *testing.T) {
	tracker := newReadTracker()
	run := tracker.begin(types.NamespacedName{Namespace: "ns", Name: "alpha"})

	run.get(&corev1.Secret{}, "ns", "creds")

	if got := tracker.readersOf(secretNamed("ns", "creds")); len(got) != 1 {
		t.Fatalf("readers = %v, want one", got)
	}
}

func TestAListReachesTheSubjectsThatListedTheKindInThatNamespaceOnly(t *testing.T) {
	tracker := newReadTracker()
	for _, ns := range []string{"a", "b"} {
		run := tracker.begin(types.NamespacedName{Namespace: ns, Name: "gauge"})
		run.list(&corev1.ConfigMap{}, ns)
		run.finish()
	}
	cluster := tracker.begin(types.NamespacedName{Name: "zone"})
	cluster.list(&corev1.ConfigMap{}, "")
	cluster.finish()

	got := subjectsOf(tracker.readersOf(&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Namespace: "a", Name: "x"}}))

	if len(got) != 2 {
		t.Fatalf("readers = %v, want the gauge of a and the cluster-scoped zone", got)
	}
}
