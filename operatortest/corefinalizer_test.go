package operatortest_test

import (
	"slices"
	"testing"

	corev1 "k8s.io/api/core/v1"

	"github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/operatortest/internal/fixture"
)

func TestACoreKindSubjectIsFinalizedUnderTheOperatorGroup(t *testing.T) {
	finalize := func(*operator.Request, *corev1.ConfigMap) *operator.Result { return operator.Release() }
	cluster := cachesWith(t, func(c *operator.Router) {
		c.Reconcile(func(*operator.Request, *corev1.ConfigMap) *operator.Result { return operator.Apply() }).Finalize(finalize)
	})
	cluster.Create(notes("settings", map[string]string{"k": "v"}))

	cluster.AssertThat[corev1.ConfigMap]("settings", "finalizer added", func(c *corev1.ConfigMap) bool {
		return slices.Contains(c.Finalizers, fixture.GroupVersion.Group+"/finalizer")
	})
	cluster.Delete[corev1.ConfigMap]("settings")

	cluster.AssertMissing[corev1.ConfigMap]("settings")
}
