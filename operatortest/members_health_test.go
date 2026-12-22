package operatortest_test

import (
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/operatortest"
	"github.com/capstan-operator/capstan/operatortest/internal/fixture"
)

func probedCaches(t *testing.T, members ...string) *operatortest.Cluster {
	t.Helper()
	opts := []operatortest.Option{operatortest.WithContext(operator.WithMemberHealthInterval(t.Context(), 200*time.Millisecond))}
	for _, name := range members {
		opts = append(opts, operatortest.WithMember(name))
	}

	return operatortest.New(t, operator.Options{
		Resources: fixture.Resources,
		Name:      "caches",
		Group:     fixture.GroupVersion.Group,
		Controllers: func(c *operator.Router, _ *operator.Config) {
			c.Reconcile(rollout(false)).Members().OwnsInMembers[corev1.ConfigMap]()
		},
	}, opts...)
}

func TestASubjectGoesNotReadyWhenItsMemberGoesSilentAndReadyAgainWhenItComesBackWithoutAnEdit(t *testing.T) {
	cluster := probedCaches(t, "eu-1", "us-1")
	cluster.Create(regionalCache("eu-1,us-1", "hello"))
	cluster.AssertCondition[fixture.Cache]("web", "Ready", metav1.ConditionTrue)

	cluster.Member("us-1").Disconnect()

	cluster.AssertCondition[fixture.Cache]("web", "Ready", metav1.ConditionFalse, "MemberUnreachable")

	cluster.Member("us-1").Reconnect()

	cluster.AssertCondition[fixture.Cache]("web", "Ready", metav1.ConditionTrue)
}

func TestAnObjectCreatedInAMemberWhileItWasUnreachableIsReadOnceItComesBackWithoutAnEdit(t *testing.T) {
	probe := func(r *operator.Request) (string, error) {
		got, err := r.Member("eu-1").Require[corev1.ConfigMap]("settings")
		if err != nil {
			return "", err
		}

		return got.Data["region"], nil
	}
	ctx := operator.WithMemberHealthInterval(t.Context(), 50*time.Millisecond)
	cluster := reading(t, probe, func(b *operator.Binding) *operator.Binding { return b.ReadsInMembers[corev1.ConfigMap]() }, operatortest.WithContext(ctx), operatortest.WithMember("eu-1"))
	cluster.Create(namedCache("web"))
	cluster.AssertCondition[fixture.Cache]("web", "Ready", metav1.ConditionFalse, "ConfigMapMissing")
	cluster.Member("eu-1").Disconnect()
	cluster.AssertCondition[fixture.Cache]("web", "Ready", metav1.ConditionFalse, "MemberUnreachable")
	inMember(t, cluster, "eu-1", settingsOf("paris"))

	cluster.Member("eu-1").Reconnect()

	cluster.AssertCondition[fixture.Cache]("web", "Ready", metav1.ConditionTrue)
	probeOut(t, cluster, "paris")
}
