package operatortest_test

import (
	"context"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"

	"github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/console"
	"github.com/capstan-operator/capstan/operatortest"
	"github.com/capstan-operator/capstan/operatortest/internal/fixture"
)

func TestAssertYAMLRendersAKubernetesObjectCleanly(t *testing.T) {
	replicas := int32(2)
	sts := &appsv1.StatefulSet{
		Name: "orders", Namespace: "db",
		Spec: appsv1.StatefulSetSpec{
			Replicas:    &replicas,
			ServiceName: "orders",
			Template: corev1.PodTemplateSpec{
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{{
						Name:  "postgres",
						Image: "postgres:17",
					}},
				},
			},
		},
	}

	operatortest.AssertYAML(t, sts)
}

func TestOutcomeAssertSnapshotCapturesAllAppliedObjects(t *testing.T) {
	reconcile := func(_ *operator.Request, _ *fixture.Cache) *operator.Result {
		return operator.Apply(
			&corev1.ConfigMap{Data: map[string]string{"mode": "prod"}},
			&corev1.Service{Spec: corev1.ServiceSpec{ClusterIP: corev1.ClusterIPNone}},
		)
	}

	outcome := operatortest.Reconcile(t, reconcile, &fixture.Cache{
		Name:      "web",
		Namespace: "apps",
	})

	outcome.AssertSnapshot()
}

type summaryCommand struct{}

func (summaryCommand) Name() string        { return "summary" }
func (summaryCommand) Description() string { return "Print a summary table" }
func (summaryCommand) Run(_ context.Context, c *console.Console) error {
	c.Line("orders-operator ready")
	c.Line("2 controllers registered")
	return nil
}

func TestOutputAssertSnapshotCapturesMultiLineStdout(t *testing.T) {
	cluster := operatortest.New(t, operator.Options{
		Resources: fixture.Resources,
		Name:      "orders-operator",
		Commands:  []operator.Command{summaryCommand{}},
	})

	cluster.Operator().Command("summary").AssertSuccess().AssertSnapshot()
}
