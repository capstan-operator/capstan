package operatortest_test

import (
	"errors"
	"testing"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/operatortest"
	"github.com/capstan-operator/capstan/operatortest/internal/fixture"
)

func TestASubjectRecoversWhenItsMemberComesBackWithoutAnEditToTheSecret(t *testing.T) {
	cluster := regionalCaches(t, false, "eu-1", "us-1")
	cluster.Create(regionalCache("eu-1,us-1", "hello"))
	cluster.Member("us-1").AssertExists[corev1.ConfigMap]("page")
	cluster.Update[fixture.Cache]("web", func(s *fixture.Cache) { s.Annotations["regions"] = "eu-1" })
	cluster.Member("us-1").AssertMissing[corev1.ConfigMap]("page")
	cluster.AssertThat[fixture.Cache]("web", "its finalizer", func(s *fixture.Cache) bool { return len(s.Finalizers) == 1 })
	cluster.Member("us-1").Disconnect()
	cluster.Update[fixture.Cache]("web", func(s *fixture.Cache) { s.Annotations["regions"] = "eu-1,us-1" })
	cluster.AssertCondition[fixture.Cache]("web", "Ready", metav1.ConditionFalse, "MemberUnreachable")

	cluster.Member("us-1").Reconnect()

	cluster.AssertCondition[fixture.Cache]("web", "Ready", metav1.ConditionTrue)
	cluster.Member("us-1").AssertExists[corev1.ConfigMap]("page")
}

func TestDeletingASubjectDoesNotWaitForAMemberItNeverDeployedTo(t *testing.T) {
	cluster := regionalCaches(t, false, "eu-1", "us-1")
	cluster.Create(regionalCache("eu-1", "hello"))
	cluster.Member("eu-1").AssertExists[corev1.ConfigMap]("page")
	cluster.Member("us-1").Stop()

	cluster.Delete[fixture.Cache]("web")

	cluster.AssertMissing[fixture.Cache]("web")
	cluster.Member("eu-1").AssertMissing[corev1.ConfigMap]("page")
}

func TestPruningAMemberWithARoleInTheWatchedNamespaceOnlyListsThatNamespace(t *testing.T) {
	cluster := regionalCaches(t, false, "eu-1")
	member := cluster.Member("eu-1")
	member.Limit()
	group := "limited-eu-1"
	role := &rbacv1.Role{
		Name:      group,
		Namespace: cluster.Namespace(),
		Rules: []rbacv1.PolicyRule{
			{APIGroups: []string{""}, Resources: []string{"configmaps"}, Verbs: []string{"*"}},
			{APIGroups: []string{"apps"}, Resources: []string{"deployments"}, Verbs: []string{"*"}},
		},
	}
	binding := &rbacv1.RoleBinding{
		Name:      group,
		Namespace: cluster.Namespace(),
		RoleRef:   rbacv1.RoleRef{APIGroup: "rbac.authorization.k8s.io", Kind: "Role", Name: group},
		Subjects:  []rbacv1.Subject{{APIGroup: "rbac.authorization.k8s.io", Kind: "Group", Name: group}},
	}
	for _, obj := range []client.Object{role, binding} {
		if err := member.Client().Create(t.Context(), obj); err != nil {
			t.Fatal(err)
		}
	}
	cluster.Create(regionalCache("eu-1", "hello"))
	member.AssertExists[corev1.ConfigMap]("page")

	cluster.Update[fixture.Cache]("web", func(s *fixture.Cache) { s.Annotations["regions"] = "" })

	member.AssertMissing[corev1.ConfigMap]("page")
	cluster.AssertThat[fixture.Cache]("web", "no finalizer", func(s *fixture.Cache) bool { return len(s.Finalizers) == 0 })
}

func TestARelabelledMemberSecretFallsBackToTheOtherSecretThatNamesTheMember(t *testing.T) {
	cluster := regionalCaches(t, false, "eu-1")
	cluster.Create(regionalCache("eu-1", "hello"))
	stored := cluster.Member("eu-1").Secret()
	twin := stored.DeepCopy()
	twin.Name = "member-twin"
	twin.ResourceVersion = ""
	cluster.Create(twin)
	cluster.Update[corev1.Secret](twin.Name, func(s *corev1.Secret) { s.Annotations = map[string]string{"touched": "yes"} })
	cluster.Update[corev1.Secret](stored.Name, func(s *corev1.Secret) { s.Annotations = map[string]string{"touched": "yes"} })

	relabel(cluster, stored, memberLabel(), "eu-9")

	cluster.Update[fixture.Cache]("web", func(s *fixture.Cache) { s.Annotations["title"] = "after" })
	cluster.Member("eu-1").AssertThat[corev1.ConfigMap]("page", "the new title", func(c *corev1.ConfigMap) bool { return c.Data["title"] == "after" })
	cluster.AssertCondition[fixture.Cache]("web", "Ready", metav1.ConditionTrue)
}

func TestAKindReadInAMemberSeesObjectsTheSubjectDoesNotOwnEvenWhenTheControllerOwnsThatKindThere(t *testing.T) {
	probe := func(r *operator.Request) (string, error) {
		got, err := r.Member("eu-1").GetKind(configMapKind, "settings")
		if err != nil || got == nil {
			return "", errors.Join(errors.New("no settings"), err)
		}

		return got.GetName(), nil
	}
	declare := func(b *operator.Binding) *operator.Binding {
		return b.OwnsInMembers[corev1.ConfigMap]().ReadsKindInMembers(configMapKind)
	}
	cluster := reading(t, probe, declare, operatortest.WithMember("eu-1"))
	inMember(t, cluster, "eu-1", settingsOf("paris"))

	cluster.Create(namedCache("web"))

	probeOut(t, cluster, "settings")
}

func TestDeletingASubjectNarrowsItsMembersNoteToTheMembersStillToSweep(t *testing.T) {
	cluster := regionalCaches(t, false, "eu-1", "us-1")
	cluster.Create(regionalCache("eu-1,us-1", "hello"))
	cluster.Member("eu-1").AssertExists[corev1.ConfigMap]("page")
	cluster.Member("us-1").AssertExists[corev1.ConfigMap]("page")
	cluster.Member("us-1").Disconnect()

	cluster.Delete[fixture.Cache]("web")

	cluster.Member("eu-1").AssertMissing[corev1.ConfigMap]("page")
	cluster.AssertThat[fixture.Cache]("web", "a members note holding only us-1", func(s *fixture.Cache) bool {
		return s.Annotations[fixture.GroupVersion.Group+"/members"] == "us-1"
	})
}
