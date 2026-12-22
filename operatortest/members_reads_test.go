package operatortest_test

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/operatortest"
	"github.com/capstan-operator/capstan/operatortest/internal/fixture"
)

func probing(probe func(*operator.Request) (string, error)) func(*operator.Request, *fixture.Cache) *operator.Result {
	return func(r *operator.Request, _ *fixture.Cache) *operator.Result {
		out, err := probe(r)
		if err != nil {
			var cond interface{ Condition() metav1.Condition }
			if errors.As(err, &cond) {
				return operator.Fail(err)
			}

			return operator.NotReady("ProbeFailed", err)
		}

		return operator.Apply(&corev1.ConfigMap{Name: "probe", Data: map[string]string{"out": out}})
	}
}

func reading(t *testing.T, probe func(*operator.Request) (string, error), declare func(*operator.Binding) *operator.Binding, with ...operatortest.Option) *operatortest.Cluster {
	t.Helper()

	return operatortest.New(t, operator.Options{
		Resources: fixture.Resources,
		Name:      "caches",
		Group:     fixture.GroupVersion.Group,
		Controllers: func(c *operator.Router, _ *operator.Config) {
			declare(c.Reconcile(probing(probe)).Members().Owns[corev1.ConfigMap]())
		},
	}, with...)
}

func inMember(t *testing.T, cluster *operatortest.Cluster, member string, obj client.Object) {
	t.Helper()
	obj.SetNamespace(cluster.Namespace())
	if err := cluster.Member(member).Client().Create(t.Context(), obj); err != nil {
		t.Fatal(err)
	}
}

func settingsOf(region string) *corev1.ConfigMap {
	return &corev1.ConfigMap{Name: "settings", Data: map[string]string{"region": region}}
}

func probeOut(t *testing.T, cluster *operatortest.Cluster, want string) {
	t.Helper()
	cluster.AssertThat[corev1.ConfigMap]("probe", "out "+want, func(c *corev1.ConfigMap) bool { return c.Data["out"] == want })
}

func probeMessage(t *testing.T, cluster *operatortest.Cluster, parts ...string) {
	t.Helper()
	cluster.AssertThat[fixture.Cache]("web", "a message with "+strings.Join(parts, ", "), func(s *fixture.Cache) bool {
		for _, part := range parts {
			if !strings.Contains(readyMessage(s), part) {
				return false
			}
		}

		return true
	})
}

func TestAReconcileGetsAndListsTypedObjectsFromAMember(t *testing.T) {
	probe := func(r *operator.Request) (string, error) {
		got, err := r.Member("eu-1").Require[corev1.ConfigMap]("settings")
		if err != nil {
			return "", err
		}
		listed, err := r.Member("us-1").List[corev1.ConfigMap](map[string]string{"tier": "web"})
		if err != nil {
			return "", err
		}

		return got.Data["region"] + "/" + string(rune('0'+len(listed))), nil
	}
	cluster := reading(t, probe, func(b *operator.Binding) *operator.Binding { return b.ReadsInMembers[corev1.ConfigMap]() }, operatortest.WithMember("eu-1"), operatortest.WithMember("us-1"))
	inMember(t, cluster, "eu-1", settingsOf("paris"))
	inMember(t, cluster, "us-1", &corev1.ConfigMap{Name: "a", Labels: map[string]string{"tier": "web"}})
	inMember(t, cluster, "us-1", &corev1.ConfigMap{Name: "b", Labels: map[string]string{"tier": "web"}})
	inMember(t, cluster, "us-1", &corev1.ConfigMap{Name: "c"})

	cluster.Create(namedCache("web"))

	probeOut(t, cluster, "paris/2")
}

func TestAMemberReadSeesTheNamespaceTheReadNamesAndGetsNilForAMissingObject(t *testing.T) {
	probe := func(r *operator.Request) (string, error) {
		eu := r.Member("eu-1")
		if missing, err := eu.Get[corev1.ConfigMap]("nothing"); err != nil || missing != nil {
			return "", errors.New("a missing object is not nil")
		}
		if eu.Exists[corev1.ConfigMap]("nothing") || !eu.Exists[corev1.ConfigMap]("settings") {
			return "", errors.New("Exists is wrong")
		}
		_, err := eu.Require[corev1.ConfigMap]("nothing")

		return "", err
	}
	cluster := reading(t, probe, func(b *operator.Binding) *operator.Binding { return b.ReadsInMembers[corev1.ConfigMap]() }, operatortest.WithMember("eu-1"))
	inMember(t, cluster, "eu-1", settingsOf("paris"))

	cluster.Create(namedCache("web"))

	cluster.AssertCondition[fixture.Cache]("web", "Ready", metav1.ConditionFalse, "ConfigMapMissing")
	probeMessage(t, cluster, "member eu-1", "ConfigMap nothing does not exist")
}

func TestAMemberReadOfAKindTheControllerDoesNotDeclareFailsAndNamesTheMember(t *testing.T) {
	probe := func(r *operator.Request) (string, error) {
		_, err := r.Member("eu-1").Get[corev1.Secret]("db-password")

		return "", err
	}
	cluster := reading(t, probe, func(b *operator.Binding) *operator.Binding { return b.ReadsInMembers[corev1.ConfigMap]() }, operatortest.WithMember("eu-1"))

	cluster.Create(namedCache("web"))

	probeMessage(t, cluster, "member eu-1: *v1.Secret is not declared on the controller, add ReadsInMembers")
}

func TestAMemberKindReadOfAKindTheControllerDoesNotDeclareFailsAndNamesTheMember(t *testing.T) {
	probe := func(r *operator.Request) (string, error) {
		_, err := r.Member("eu-1").GetKind(configMapKind, "settings")

		return "", err
	}
	cluster := reading(t, probe, func(b *operator.Binding) *operator.Binding { return b }, operatortest.WithMember("eu-1"))

	cluster.Create(namedCache("web"))

	probeMessage(t, cluster, "member eu-1: kind /v1, Kind=ConfigMap is not declared on the controller, add ReadsKindInMembers")
}

func TestAMemberLogReadWithoutReadsLogsInMembersFailsAndNamesTheMember(t *testing.T) {
	probe := func(r *operator.Request) (string, error) { return r.Member("eu-1").Logs("web-0") }
	cluster := reading(t, probe, func(b *operator.Binding) *operator.Binding { return b }, operatortest.WithMember("eu-1"))

	cluster.Create(namedCache("web"))

	probeMessage(t, cluster, "member eu-1: Logs needs ReadsLogsInMembers() on the controller")
}

func TestAReadFromAMemberOfAControllerWithoutMembersFails(t *testing.T) {
	cluster := operatortest.New(t, operator.Options{
		Resources: fixture.Resources,
		Name:      "caches",
		Group:     fixture.GroupVersion.Group,
		Controllers: func(c *operator.Router, _ *operator.Config) {
			c.Reconcile(probing(func(r *operator.Request) (string, error) {
				_, err := r.Member("eu-1").Get[corev1.ConfigMap]("settings")

				return "", err
			})).Owns[corev1.ConfigMap]()
		},
	})

	cluster.Create(namedCache("web"))

	probeMessage(t, cluster, "member eu-1: Member needs Members() on the controller")
}

func TestChangingAWatchedObjectInAMemberReconcilesTheSubjectThatReadIt(t *testing.T) {
	probe := func(r *operator.Request) (string, error) {
		got, err := r.Member("eu-1").Require[corev1.ConfigMap]("settings")
		if err != nil {
			return "", err
		}

		return got.Data["region"], nil
	}
	cluster := reading(t, probe, func(b *operator.Binding) *operator.Binding { return b.WatchesInMembers[corev1.ConfigMap]() }, operatortest.WithMember("eu-1"))
	inMember(t, cluster, "eu-1", settingsOf("paris"))
	cluster.Create(namedCache("web"))
	probeOut(t, cluster, "paris")

	cluster.Member("eu-1").Update[corev1.ConfigMap]("settings", func(c *corev1.ConfigMap) { c.Data["region"] = "lyon" })

	probeOut(t, cluster, "lyon")
}

func TestCreatingAWatchedObjectInAMemberReconcilesTheSubjectThatListedItsKind(t *testing.T) {
	probe := func(r *operator.Request) (string, error) {
		listed, err := r.Member("eu-1").List[corev1.ConfigMap](map[string]string{"tier": "web"})

		return string(rune('0' + len(listed))), err
	}
	cluster := reading(t, probe, func(b *operator.Binding) *operator.Binding { return b.WatchesInMembers[corev1.ConfigMap]() }, operatortest.WithMember("eu-1"), operatortest.WithMember("us-1"))
	cluster.Create(namedCache("web"))
	probeOut(t, cluster, "0")

	inMember(t, cluster, "us-1", &corev1.ConfigMap{Name: "elsewhere", Labels: map[string]string{"tier": "web"}})
	inMember(t, cluster, "eu-1", &corev1.ConfigMap{Name: "here", Labels: map[string]string{"tier": "web"}})

	probeOut(t, cluster, "1")
}

func TestKindReadsGetAndListUnstructuredObjectsFromAMember(t *testing.T) {
	probe := func(r *operator.Request) (string, error) {
		eu := r.Member("eu-1")
		got, err := eu.GetKind(configMapKind, "settings")
		if err != nil || got == nil {
			return "", errors.Join(errors.New("no settings"), err)
		}
		listed, err := eu.ListKind(configMapKind, map[string]string{"tier": "web"})
		if err != nil {
			return "", err
		}
		region, _, _ := unstructured.NestedString(got.Object, "data", "region")

		return region + "/" + string(rune('0'+len(listed))), nil
	}
	cluster := reading(t, probe, func(b *operator.Binding) *operator.Binding { return b.WatchesKindInMembers(configMapKind) }, operatortest.WithMember("eu-1"))
	inMember(t, cluster, "eu-1", settingsOf("paris"))
	cluster.Create(namedCache("web"))
	probeOut(t, cluster, "paris/0")

	inMember(t, cluster, "eu-1", &corev1.ConfigMap{Name: "web", Labels: map[string]string{"tier": "web"}})

	probeOut(t, cluster, "paris/1")
}

func TestAKindWatchedBothTypedAndByKindInAMemberWakesTheSubjectThatReadItByKind(t *testing.T) {
	probe := func(r *operator.Request) (string, error) {
		got, err := r.Member("eu-1").GetKind(configMapKind, "settings")
		if err != nil || got == nil {
			return "", errors.Join(errors.New("no settings"), err)
		}
		region, _, _ := unstructured.NestedString(got.Object, "data", "region")

		return region, nil
	}
	cluster := reading(t, probe, func(b *operator.Binding) *operator.Binding {
		return b.WatchesInMembers[corev1.ConfigMap]().WatchesKindInMembers(configMapKind)
	}, operatortest.WithMember("eu-1"))
	inMember(t, cluster, "eu-1", settingsOf("paris"))
	cluster.Create(namedCache("web"))
	probeOut(t, cluster, "paris")

	cluster.Member("eu-1").Update[corev1.ConfigMap]("settings", func(c *corev1.ConfigMap) { c.Data["region"] = "lyon" })

	probeOut(t, cluster, "lyon")
}

func TestAMemberThatNoSecretDescribesFailsTheReadWithMemberUnknown(t *testing.T) {
	probe := func(r *operator.Request) (string, error) {
		_, err := r.Member("nowhere").Get[corev1.ConfigMap]("settings")

		return "", err
	}
	cluster := reading(t, probe, func(b *operator.Binding) *operator.Binding { return b.ReadsInMembers[corev1.ConfigMap]() }, operatortest.WithMember("eu-1"))

	cluster.Create(namedCache("web"))

	cluster.AssertCondition[fixture.Cache]("web", "Ready", metav1.ConditionFalse, "MemberUnknown")
	probeMessage(t, cluster, "member nowhere")
}

func TestAnUnreachableMemberFailsTheReadWithMemberUnreachableAndTheOtherMemberStillReads(t *testing.T) {
	probe := func(r *operator.Request) (string, error) {
		if _, err := r.Member("eu-1").Require[corev1.ConfigMap]("settings"); err != nil {
			return "", err
		}
		_, err := r.Member("us-1").Get[corev1.ConfigMap]("settings")

		return "", err
	}
	cluster := reading(t, probe, func(b *operator.Binding) *operator.Binding { return b.ReadsInMembers[corev1.ConfigMap]() }, operatortest.WithMember("eu-1"), operatortest.WithMember("us-1"))
	inMember(t, cluster, "eu-1", settingsOf("paris"))
	cluster.Member("us-1").Stop()

	cluster.Create(namedCache("web"))

	cluster.AssertCondition[fixture.Cache]("web", "Ready", metav1.ConditionFalse, "MemberUnreachable")
	probeMessage(t, cluster, "member us-1")
}

func TestAMemberThatComesBackIsReadAgain(t *testing.T) {
	probe := func(r *operator.Request) (string, error) {
		got, err := r.Member("eu-1").Require[corev1.ConfigMap]("settings")
		if err != nil {
			return "", err
		}

		return got.Data["region"], nil
	}
	cluster := reading(t, probe, func(b *operator.Binding) *operator.Binding { return b.ReadsInMembers[corev1.ConfigMap]() }, operatortest.WithMember("eu-1"))
	inMember(t, cluster, "eu-1", settingsOf("paris"))
	cluster.Create(namedCache("web"))
	probeOut(t, cluster, "paris")
	cluster.Member("eu-1").Disconnect()
	cluster.Update[fixture.Cache]("web", func(c *fixture.Cache) { c.Spec.Replicas = 2 })
	cluster.AssertCondition[fixture.Cache]("web", "Ready", metav1.ConditionFalse, "MemberUnreachable")

	cluster.Member("eu-1").Reconnect()

	cluster.AssertCondition[fixture.Cache]("web", "Ready", metav1.ConditionTrue)
}

func TestMemberLogsAreTheFakeOfThatMember(t *testing.T) {
	probe := func(r *operator.Request) (string, error) {
		eu, err := r.Member("eu-1").Logs("web-0", operator.LogTail(5))
		if err != nil {
			return "", err
		}
		us, err := r.Member("us-1").Logs("web-0")
		if err != nil {
			return "", err
		}

		return eu + "|" + us, nil
	}
	cluster := reading(t, probe, func(b *operator.Binding) *operator.Binding { return b.ReadsLogsInMembers() }, operatortest.WithMember("eu-1"), operatortest.WithMember("us-1"))
	cluster.Member("eu-1").Pod("web-0").Logs("boot eu")
	cluster.Member("us-1").Pod("web-0").Logs("boot us")

	cluster.Create(namedCache("web"))

	probeOut(t, cluster, "boot eu|boot us")
}

func TestAMemberPodWithNoFakeLogsFailsTheReadAndNamesThePod(t *testing.T) {
	probe := func(r *operator.Request) (string, error) { return r.Member("eu-1").Logs("web-0") }
	cluster := reading(t, probe, func(b *operator.Binding) *operator.Binding { return b.ReadsLogsInMembers() }, operatortest.WithMember("eu-1"))

	cluster.Create(namedCache("web"))

	probeMessage(t, cluster, "no fake logs for pod", "web-0")
}

func TestASecretReadFromAMemberIsHiddenInTheCondition(t *testing.T) {
	probe := func(r *operator.Request) (string, error) {
		creds, err := r.Member("eu-1").Require[corev1.Secret]("db-password")
		if err != nil {
			return "", err
		}

		return "", errors.New("login with " + string(creds.Data["password"]) + " failed")
	}
	cluster := reading(t, probe, func(b *operator.Binding) *operator.Binding { return b.ReadsInMembers[corev1.Secret]() }, operatortest.WithMember("eu-1"))
	inMember(t, cluster, "eu-1", &corev1.Secret{Name: "db-password", Data: map[string][]byte{"password": []byte("s3cret-pass")}})

	cluster.Create(namedCache("web"))

	cluster.AssertThat[fixture.Cache]("web", "a redacted message", func(s *fixture.Cache) bool {
		return readyMessage(s) == "login with [redacted] failed"
	})
}

func TestADatabaseReadsThePasswordAndThePodStatusInTheMemberThatRunsIt(t *testing.T) {
	probe := func(r *operator.Request) (string, error) {
		eu := r.Member("eu-1")
		if _, err := eu.Require[corev1.Secret]("db-password"); err != nil {
			return "", err
		}
		pod, err := eu.Require[corev1.Pod]("db-0")
		if err != nil {
			return "", err
		}

		return string(pod.Status.Phase), nil
	}
	declare := func(b *operator.Binding) *operator.Binding {
		return b.ReadsInMembers[corev1.Secret]().WatchesInMembers[corev1.Pod]()
	}
	cluster := reading(t, probe, declare, operatortest.WithMember("eu-1"), operatortest.WithMember("us-1"))
	inMember(t, cluster, "eu-1", &corev1.Secret{Name: "db-password", Data: map[string][]byte{"password": []byte("s3cret-pass")}})
	pod := &corev1.Pod{Name: "db-0", Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "db", Image: "postgres"}}}}
	inMember(t, cluster, "eu-1", pod)
	cluster.Create(namedCache("web"))
	probeOut(t, cluster, "Pending")

	running := cluster.Member("eu-1").Get[corev1.Pod]("db-0")
	running.Status.Phase = corev1.PodRunning
	if err := cluster.Member("eu-1").Client().Status().Update(t.Context(), running); err != nil {
		t.Fatal(err)
	}

	probeOut(t, cluster, "Running")
}

func TestBuildAddsTheReadsInMembersToTheMemberRole(t *testing.T) {
	cluster := operatortest.New(t, operator.Options{
		Resources: fixture.Resources,
		Name:      "caches",
		Group:     fixture.GroupVersion.Group,
		Controllers: func(c *operator.Router, _ *operator.Config) {
			c.Reconcile(rollout(false)).Members().
				OwnsInMembers[corev1.ConfigMap]().
				ReadsInMembers[corev1.Secret]().
				WatchesInMembers[corev1.Pod]().
				ReadsKindInMembers(schema.GroupVersionKind{Group: "apps", Version: "v1", Kind: "Deployment"}).
				ReadsLogsInMembers()
		},
	})
	dir := inTempProject(t)

	cluster.Operator().Command("build").AssertSuccess()

	data, err := os.ReadFile(filepath.Join(dir, "deploy/rbac/member-role.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	docs := documents(t, string(data))
	if len(docs) != 1 {
		t.Fatalf("documents:\n%s", data)
	}
	rules, _, err := unstructured.NestedSlice(docs[0].Object, "rules")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, raw := range rules {
		rule := raw.(map[string]any)
		got = append(got, formatRule(rule))
	}
	want := []string{
		"[] [configmaps] get,list,watch,create,update,patch,delete",
		"[] [pods secrets] get,list,watch",
		"[] [pods/log] get",
		"[apps] [deployments] get,list,watch",
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("member rules (-want +got):\n%s", diff)
	}
}

func formatRule(rule map[string]any) string {
	var verbs []string
	for _, v := range rule["verbs"].([]any) {
		verbs = append(verbs, v.(string))
	}
	var groups []string
	for _, g := range rule["apiGroups"].([]any) {
		groups = append(groups, g.(string))
	}
	var resources []string
	for _, r := range rule["resources"].([]any) {
		resources = append(resources, r.(string))
	}

	return "[" + strings.Join(groups, " ") + "] [" + strings.Join(resources, " ") + "] " + strings.Join(verbs, ",")
}

func TestAReconcileTestReadsTheObjectsGivenForAMember(t *testing.T) {
	handler := func(r *operator.Request, _ *fixture.Cache) *operator.Result {
		got, err := r.Member("eu-1").Require[corev1.ConfigMap]("settings")
		if err != nil {
			return operator.Fail(err)
		}
		logs, err := r.Member("eu-1").Logs("web-0")
		if err != nil {
			return operator.Fail(err)
		}

		return operator.Apply(&corev1.ConfigMap{Name: "probe", Data: map[string]string{"out": got.Data["region"] + "/" + logs}})
	}

	subject := namedCache("web")
	subject.Namespace = "caches"
	outcome := operatortest.Reconcile(t, handler, subject,
		operatortest.WithMemberObjects("eu-1", settingsOf("paris")),
		operatortest.WithMemberLogs("eu-1", "web-0", "boot ok"),
	)

	if got := outcome.Applied[corev1.ConfigMap]("probe"); got.Data["out"] != "paris/boot ok" {
		t.Fatalf("data = %v", got.Data)
	}
}

func TestAMemberThatNeverAnswersFailsTheReadWithMemberUnreachableWithinTheTimeoutAndTheOtherMembersStillGetTheirObjects(t *testing.T) {
	handler := func(r *operator.Request, cache *fixture.Cache) *operator.Result {
		result := operator.To("eu-1", page(cache))
		if _, err := r.Member("us-1").Get[corev1.ConfigMap]("settings"); err != nil {
			return operator.Fail(err).To("eu-1", page(cache))
		}

		return result
	}
	cluster := operatortest.New(t, operator.Options{
		Resources: fixture.Resources,
		Name:      "caches",
		Group:     fixture.GroupVersion.Group,
		Controllers: func(c *operator.Router, _ *operator.Config) {
			c.Reconcile(handler).Members().OwnsInMembers[corev1.ConfigMap]().ReadsInMembers[corev1.ConfigMap]()
		},
	}, operatortest.WithMember("eu-1"), operatortest.WithMember("us-1"), operatortest.Timeout(30*time.Second))
	cluster.Member("us-1").Hang()
	started := time.Now()

	cluster.Create(regionalCache("eu-1", "hello"))

	cluster.AssertCondition[fixture.Cache]("web", "Ready", metav1.ConditionFalse, "MemberUnreachable")
	probeMessage(t, cluster, "member us-1")
	cluster.Member("eu-1").AssertExists[corev1.ConfigMap]("page")
	if elapsed := time.Since(started); elapsed > 15*time.Second {
		t.Fatalf("the read took %v", elapsed)
	}
}

func configMapsOnly() rbacv1.PolicyRule {
	return rbacv1.PolicyRule{APIGroups: []string{""}, Resources: []string{"configmaps"}, Verbs: []string{"*"}}
}

func TestAMemberRoleMissingAReadKindStillRunsTheSubjectAgainWhenAnOwnedObjectDrifts(t *testing.T) {
	cluster := operatortest.New(t, operator.Options{
		Resources: fixture.Resources,
		Name:      "caches",
		Group:     fixture.GroupVersion.Group,
		Controllers: func(c *operator.Router, _ *operator.Config) {
			c.Reconcile(rollout(false)).Members().OwnsInMembers[corev1.ConfigMap]().WatchesInMembers[corev1.Pod]()
		},
	}, operatortest.WithMember("eu-1"))
	cluster.Member("eu-1").Limit(configMapsOnly())
	cluster.Create(regionalCache("eu-1", "hello"))
	cluster.Member("eu-1").AssertExists[corev1.ConfigMap]("page")

	cluster.Member("eu-1").Update[corev1.ConfigMap]("page", func(c *corev1.ConfigMap) { c.Data["title"] = "drifted" })

	cluster.Member("eu-1").AssertThat[corev1.ConfigMap]("page", "the title applied again", func(c *corev1.ConfigMap) bool { return c.Data["title"] == "hello" })
}

func TestAMemberReadOfAKindThatTheControllerOnlyOwnsInMembersIsRefused(t *testing.T) {
	probe := func(r *operator.Request) (string, error) {
		_, err := r.Member("eu-1").Get[corev1.ConfigMap]("settings")

		return "", err
	}
	cluster := reading(t, probe, func(b *operator.Binding) *operator.Binding { return b.OwnsInMembers[corev1.ConfigMap]() }, operatortest.WithMember("eu-1"))
	inMember(t, cluster, "eu-1", settingsOf("paris"))

	cluster.Create(namedCache("web"))

	probeMessage(t, cluster, "member eu-1: *v1.ConfigMap is not declared on the controller, add ReadsInMembers or WatchesInMembers")
}

func TestAKindReadOnAMemberThatNeverAnswersFailsWithMemberUnreachableWithinTheTimeout(t *testing.T) {
	probe := func(r *operator.Request) (string, error) {
		_, err := r.Member("eu-1").GetKind(configMapKind, "settings")

		return "", err
	}
	cluster := reading(t, probe, func(b *operator.Binding) *operator.Binding { return b.ReadsKindInMembers(configMapKind) }, operatortest.WithMember("eu-1"), operatortest.Timeout(30*time.Second))
	cluster.Member("eu-1").Hang()
	started := time.Now()

	cluster.Create(namedCache("web"))

	cluster.AssertCondition[fixture.Cache]("web", "Ready", metav1.ConditionFalse, "MemberUnreachable")
	probeMessage(t, cluster, "member eu-1")
	if elapsed := time.Since(started); elapsed > 15*time.Second {
		t.Fatalf("the read took %v", elapsed)
	}
}

func TestAReadOfAKindTheMemberRoleForbidsFailsWithMemberUnreachableWhenTheCacheDoesNotSync(t *testing.T) {
	probe := func(r *operator.Request) (string, error) {
		_, err := r.Member("eu-1").Get[corev1.Pod]("db-0")

		return "", err
	}
	cluster := reading(t, probe, func(b *operator.Binding) *operator.Binding { return b.ReadsInMembers[corev1.Pod]() }, operatortest.WithMember("eu-1"), operatortest.Timeout(30*time.Second))
	cluster.Member("eu-1").Limit(configMapsOnly())

	cluster.Create(namedCache("web"))

	cluster.AssertCondition[fixture.Cache]("web", "Ready", metav1.ConditionFalse, "MemberUnreachable")
	probeMessage(t, cluster, "member eu-1: get *v1.Pod db-0")
}

func TestAMemberReadOutsideTheWatchedNamespacesFails(t *testing.T) {
	probe := func(r *operator.Request) (string, error) {
		_, err := r.Member("eu-1").Get[corev1.ConfigMap]("settings", operator.In("outside"))

		return "", err
	}
	cluster := reading(t, probe, func(b *operator.Binding) *operator.Binding { return b.ReadsInMembers[corev1.ConfigMap]() }, operatortest.WithMember("eu-1"))
	outside := &corev1.Namespace{Name: "outside"}
	if err := cluster.Member("eu-1").Client().Create(t.Context(), outside); err != nil {
		t.Fatal(err)
	}

	cluster.Create(namedCache("web"))

	probeMessage(t, cluster, "member eu-1: get *v1.ConfigMap settings", "outside")
}

func TestBuildWithAWatchNamespaceWritesARoleInThatNamespaceForTheMemberReads(t *testing.T) {
	cluster := operatortest.New(t, operator.Options{
		Resources: fixture.Resources,
		Name:      "caches",
		Group:     fixture.GroupVersion.Group,
		Controllers: func(c *operator.Router, _ *operator.Config) {
			c.Reconcile(rollout(false)).Members().
				OwnsInMembers[corev1.ConfigMap]().
				ReadsInMembers[corev1.Secret]().
				ReadsInMembers[corev1.Node]().
				ReadsLogsInMembers()
		},
	})
	dir := inTempProject(t)

	cluster.Operator().Command("build", "--watch-namespace=caches").AssertSuccess()

	data, err := os.ReadFile(filepath.Join(dir, "deploy/rbac/member-role.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	docs := documents(t, string(data))
	if diff := cmp.Diff([]string{"Role", "ClusterRole"}, kinds(docs)); diff != "" {
		t.Fatalf("kinds (-want +got):\n%s", diff)
	}
	if docs[0].GetNamespace() != "caches" || strings.Contains(documentOf(t, docs[0]), "nodes") || !strings.Contains(documentOf(t, docs[0]), "secrets") {
		t.Fatalf("role:\n%s", data)
	}
	if !strings.Contains(documentOf(t, docs[1]), "nodes") || strings.Contains(documentOf(t, docs[1]), "secrets") {
		t.Fatalf("cluster role:\n%s", data)
	}
}

func TestAReconcileTestThatOnlyFakesMemberLogsStillReadsThem(t *testing.T) {
	handler := func(r *operator.Request, _ *fixture.Cache) *operator.Result {
		logs, err := r.Member("eu-1").Logs("web-0")
		if err != nil {
			return operator.Fail(err)
		}

		return operator.Apply(&corev1.ConfigMap{Name: "probe", Data: map[string]string{"out": logs}})
	}
	subject := namedCache("web")
	subject.Namespace = "caches"

	outcome := operatortest.Reconcile(t, handler, subject, operatortest.WithMemberLogs("eu-1", "web-0", "boot ok"))

	if got := outcome.Applied[corev1.ConfigMap]("probe"); got.Data["out"] != "boot ok" {
		t.Fatalf("data = %v", got.Data)
	}
}

func TestAMemberReadsARequiredKindInstalledInTheMember(t *testing.T) {
	probe := func(r *operator.Request) (string, error) {
		got, err := r.Member("eu-1").Require[fixture.Gadget]("lever")
		if err != nil {
			return "", err
		}

		return strconv.Itoa(int(got.Spec.Size)), nil
	}
	cluster := operatortest.New(t, operator.Options{
		Resources: fixture.Resources,
		Requires:  fixture.Required,
		Name:      "caches",
		Group:     fixture.GroupVersion.Group,
		Controllers: func(c *operator.Router, _ *operator.Config) {
			c.Reconcile(probing(probe)).Members().ReadsInMembers[fixture.Gadget]().Owns[corev1.ConfigMap]()
		},
	}, operatortest.WithMember("eu-1"))
	inMember(t, cluster, "eu-1", &fixture.Gadget{Name: "lever", Spec: fixture.GadgetSpec{Size: 7}})

	cluster.Create(namedCache("web"))

	probeOut(t, cluster, "7")
}
