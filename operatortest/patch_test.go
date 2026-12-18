package operatortest_test

import (
	"fmt"
	"slices"
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/operatortest"
	"github.com/capstan-operator/capstan/operatortest/internal/fixture"
)

func cachesWith(t testing.TB, bind func(*operator.Router)) *operatortest.Cluster {
	t.Helper()

	return operatortest.New(t, operator.Options{
		Resources:   fixture.Resources,
		Name:        "caches",
		Group:       fixture.GroupVersion.Group,
		Controllers: func(c *operator.Router, _ *operator.Config) { bind(c) },
	})
}

func notes(name string, data map[string]string) *corev1.ConfigMap {
	return &corev1.ConfigMap{Name: name, Data: data}
}

func ownedBy(cluster *operatortest.Cluster, cm *corev1.ConfigMap) *corev1.ConfigMap {
	owner := cluster.Get[fixture.Cache]("sessions")
	cm.OwnerReferences = []metav1.OwnerReference{*metav1.NewControllerRef(owner, fixture.GroupVersion.WithKind("Cache"))}

	return cm
}

func notesIn(cache *fixture.Cache, name string, data map[string]string) *corev1.ConfigMap {
	cm := notes(name, data)
	cm.Namespace = cache.Namespace

	return cm
}

func patching(_ *operator.Request, cache *fixture.Cache) *operator.Result {
	return operator.Apply().Patch(notesIn(cache, "notes", map[string]string{"a": "patched"}), notesIn(cache, "missing", map[string]string{"a": "patched"}))
}

func TestPatchAppliesToAnExistingObjectAndKeepsTheFieldsItDoesNotCarry(t *testing.T) {
	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(patching).Patches[corev1.ConfigMap]() })
	cluster.Create(notes("notes", map[string]string{"a": "original", "b": "kept"}))

	cluster.Create(cache(1))

	cluster.AssertThat[corev1.ConfigMap]("notes", "a patched and b kept", func(cm *corev1.ConfigMap) bool {
		return cm.Data["a"] == "patched" && cm.Data["b"] == "kept"
	})
}

func TestPatchDoesNotCreateAMissingObject(t *testing.T) {
	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(patching).Patches[corev1.ConfigMap]() })
	cluster.Create(notes("notes", map[string]string{"a": "original"}))

	cluster.Create(cache(1))

	cluster.AssertCondition[fixture.Cache]("sessions", "Ready", metav1.ConditionTrue, "Ready")
	cluster.AssertThat[corev1.ConfigMap]("notes", "a patched", func(cm *corev1.ConfigMap) bool { return cm.Data["a"] == "patched" })
	cluster.AssertMissingIn[corev1.ConfigMap](cluster.Namespace(), "missing")
}

func TestPatchAddsNoOwnerReference(t *testing.T) {
	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(patching).Patches[corev1.ConfigMap]() })
	cluster.Create(notes("notes", map[string]string{"a": "original"}))

	cluster.Create(cache(1))

	cluster.AssertThat[corev1.ConfigMap]("notes", "a patched and no owner", func(cm *corev1.ConfigMap) bool {
		return cm.Data["a"] == "patched" && len(cm.OwnerReferences) == 0
	})
}

func TestPruneDoesNotDeleteAPatchedObjectThatTheSubjectOwns(t *testing.T) {
	handler := func(_ *operator.Request, cache *fixture.Cache) *operator.Result {
		cache.Status.Seen = fmt.Sprint(cache.Spec.Replicas)

		return operator.Apply().Patch(notesIn(cache, "kept", map[string]string{"a": "patched"}))
	}
	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(handler).Owns[corev1.ConfigMap]().Patches[corev1.ConfigMap]() })
	cluster.Create(cache(1))
	cluster.Create(ownedBy(cluster, notes("kept", map[string]string{"a": "original"})))
	cluster.Create(ownedBy(cluster, notes("stale", nil)))

	cluster.Update[fixture.Cache]("sessions", func(s *fixture.Cache) { s.Spec.Replicas = 2 })

	cluster.AssertThat[fixture.Cache]("sessions", "the second reconcile", func(s *fixture.Cache) bool { return s.Status.Seen == "2" })
	cluster.AssertMissingIn[corev1.ConfigMap](cluster.Namespace(), "stale")
	cluster.AssertThat[corev1.ConfigMap]("kept", "a patched", func(cm *corev1.ConfigMap) bool { return cm.Data["a"] == "patched" })
}

func TestReadyIgnoresAPatchedObjectThatIsNotCurrent(t *testing.T) {
	handler := func(_ *operator.Request, cache *fixture.Cache) *operator.Result {
		return operator.Apply().Patch(&corev1.PersistentVolumeClaim{Name: "pending", Namespace: cache.Namespace, Labels: map[string]string{"patched": "yes"}})
	}
	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(handler).Patches[corev1.PersistentVolumeClaim]() })
	cluster.Create(&corev1.PersistentVolumeClaim{
		Name: "pending",
		Spec: corev1.PersistentVolumeClaimSpec{
			AccessModes: []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce},
			Resources:   corev1.VolumeResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("1Gi")}},
		},
	})

	cluster.Create(cache(1))

	cluster.AssertThat[corev1.PersistentVolumeClaim]("pending", "the patched label", func(c *corev1.PersistentVolumeClaim) bool { return c.Labels["patched"] == "yes" })
	cluster.AssertCondition[fixture.Cache]("sessions", "Ready", metav1.ConditionTrue, "Ready")
}

func TestAPrunedResultWithANotReadyOverrideDeletesNothing(t *testing.T) {
	handler := func(_ *operator.Request, cache *fixture.Cache) *operator.Result {
		cache.Status.Seen = fmt.Sprint(cache.Spec.Replicas)

		return operator.Apply().NotReadyf("OnHold", "waiting")
	}
	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(handler).Owns[corev1.ConfigMap]() })
	cluster.Create(cache(1))
	cluster.Create(ownedBy(cluster, notes("stale", nil)))

	cluster.Update[fixture.Cache]("sessions", func(s *fixture.Cache) { s.Spec.Replicas = 2 })

	cluster.AssertThat[fixture.Cache]("sessions", "the second reconcile", func(s *fixture.Cache) bool { return s.Status.Seen == "2" })
	cluster.AssertCondition[fixture.Cache]("sessions", "Ready", metav1.ConditionFalse, "OnHold")
	cluster.AssertExists[corev1.ConfigMap]("stale")
}

func TestAPrunedResultThatAppliesNothingDeletesEveryOwnedObjectWhetherReadyIsComputedOrSet(t *testing.T) {
	tests := map[string]func(*operator.Result) *operator.Result{
		"computed": func(r *operator.Result) *operator.Result { return r },
		"set":      func(r *operator.Result) *operator.Result { return r.Ready("Done", "nothing matches") },
	}

	for name, ready := range tests {
		t.Run(name, func(t *testing.T) {
			handler := func(*operator.Request, *fixture.Cache) *operator.Result { return ready(operator.Apply()) }
			cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(handler).Owns[corev1.ConfigMap]() })
			cluster.Create(cache(1))
			cluster.Create(ownedBy(cluster, notes("stale", nil)))

			cluster.AssertMissingIn[corev1.ConfigMap](cluster.Namespace(), "stale")
		})
	}
}

func TestPatchesGivesGetListWatchAndPatchOnly(t *testing.T) {
	rules, err := operator.Rules(operator.Options{Resources: fixture.Resources, Controllers: func(c *operator.Router, _ *operator.Config) {
		c.Reconcile(patching).Patches[corev1.ConfigMap]()
	}})
	if err != nil {
		t.Fatal(err)
	}

	var got []string
	for _, rule := range rules {
		if rule.APIGroups[0] == "" && slices.Contains(rule.Resources, "configmaps") {
			got = rule.Verbs
		}
	}
	if want := []string{"get", "list", "watch", "patch"}; !slices.Equal(got, want) {
		t.Fatalf("verbs = %v, want %v", got, want)
	}
}
