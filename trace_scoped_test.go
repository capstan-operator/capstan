package operator

import (
	"errors"
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	"github.com/capstan-operator/capstan/internal/scope"
)

func TestAnApplyInAMemberScopeLandsInTheTraceOfTheRun(t *testing.T) {
	ctx := scope.With(t.Context(), &application{clock: &scope.Clock{}, traces: newTraceStore(traceSubjects)})
	gvk := schema.GroupVersionKind{Version: "v1", Kind: "ConfigMap"}
	run := newTraceRun(ctx, reconcile.Request{}, gvk)
	obj := &corev1.ConfigMap{Namespace: "caches", Name: "settings"}

	child := run.in("eu-1")
	child.apply(obj, "eu-1", "apply")
	child.applyFailed(obj, "eu-1", errors.New("denied"))
	child.pruned(obj, "eu-1", "unlisted")
	run.finish(reconcile.Result{}, nil)

	explained, ok := run.store.get(run.key)
	if !ok || len(explained.Traces) != 1 {
		t.Fatalf("stored = %v, traces = %d", ok, len(explained.Traces))
	}
	if got := explained.Traces[0]; len(got.Applied) != 2 || len(got.Pruned) != 1 {
		t.Fatalf("applied = %d, pruned = %d, want 2 and 1", len(got.Applied), len(got.Pruned))
	}
}
