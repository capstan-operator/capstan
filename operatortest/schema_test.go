package operatortest_test

import (
	"testing"

	autoscalingv1 "k8s.io/api/autoscaling/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/capstan-operator/capstan/operatortest/internal/fixture"
)

func TestAParentTheUserLeftOutGetsTheDefaultOfItsField(t *testing.T) {
	cluster := caches(t)
	bare := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "cache.example.com/v1",
		"kind":       "Cache",
		"metadata":   map[string]any{"name": "bare", "namespace": cluster.Namespace()},
		"spec":       map[string]any{"replicas": int64(1)},
	}}

	if err := cluster.Client().Create(t.Context(), bare); err != nil {
		t.Fatal(err)
	}

	if got := cluster.Get[fixture.Cache]("bare").Spec.Storage.Size; got != "10Gi" {
		t.Fatalf("storage size = %q, want 10Gi", got)
	}
}

func TestACacheWithNoSpecAtAllGetsItsDefaults(t *testing.T) {
	cluster := caches(t)
	bare := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "cache.example.com/v1",
		"kind":       "Cache",
		"metadata":   map[string]any{"name": "nospec", "namespace": cluster.Namespace()},
	}}

	if err := cluster.Client().Create(t.Context(), bare); err != nil {
		t.Fatal(err)
	}

	spec := cluster.Get[fixture.Cache]("nospec").Spec
	if spec.Replicas != 1 || spec.Storage.Size != "10Gi" {
		t.Fatalf("spec = %+v", spec)
	}
}

func TestTheScaleSubresourceChangesTheReplicasAndShowsTheSelector(t *testing.T) {
	cluster := caches(t)
	cluster.Create(cache(1))
	cluster.AssertThat[fixture.Cache]("sessions", "a selector", func(s *fixture.Cache) bool { return s.Status.Selector != "" })
	sessions := cluster.Get[fixture.Cache]("sessions")

	scale := &autoscalingv1.Scale{Spec: autoscalingv1.ScaleSpec{Replicas: 3}}
	if err := cluster.Client().SubResource("scale").Update(t.Context(), sessions, client.WithSubResourceBody(scale)); err != nil {
		t.Fatal(err)
	}

	cluster.AssertThat[fixture.Cache]("sessions", "3 replicas in the spec and the status", func(s *fixture.Cache) bool {
		return s.Spec.Replicas == 3 && s.Status.Replicas == 3
	})
	var read autoscalingv1.Scale
	if err := cluster.Client().SubResource("scale").Get(t.Context(), sessions, &read); err != nil {
		t.Fatal(err)
	}
	if read.Status.Replicas != 3 || read.Status.Selector != "app.kubernetes.io/instance=sessions,app.kubernetes.io/name=cache" {
		t.Fatalf("scale status = %+v", read.Status)
	}
}

func TestACELRuleOnADefaultedFieldNeedsNoHasGuardBecauseTheDefaultOfTheParentHoldsIt(t *testing.T) {
	cluster := caches(t)

	cluster.AssertCreateRejected(cache(1, func(s *fixture.Cache) { s.Spec.Storage.Size = "none" }), "the storage size cannot be none")
	cluster.Create(cache(1))
}
