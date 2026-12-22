package operatortest_test

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/operatortest"
	"github.com/capstan-operator/capstan/operatortest/internal/fixture"
)

func regionsOf(cache *fixture.Cache) []string {
	return strings.FieldsFunc(cache.Annotations["regions"], func(r rune) bool { return r == ',' })
}

func page(cache *fixture.Cache) *corev1.ConfigMap {
	return &corev1.ConfigMap{Name: "page", Data: map[string]string{"title": cache.Annotations["title"]}}
}

func web(_ *fixture.Cache) *appsv1.Deployment {
	labels := map[string]string{"app": "web"}

	return &appsv1.Deployment{
		Name: "web",
		Spec: appsv1.DeploymentSpec{
			Replicas: new(int32(1)),
			Selector: &metav1.LabelSelector{MatchLabels: labels},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: labels},
				Spec:       corev1.PodSpec{Containers: []corev1.Container{{Name: "web", Image: "registry.k8s.io/pause:3.10"}}},
			},
		},
	}
}

func readyMessage(cache *fixture.Cache) string {
	if cond := meta.FindStatusCondition(*operator.ConditionsOf(cache), "Ready"); cond != nil {
		return cond.Message
	}

	return ""
}

func rollout(withDeployment bool) func(*operator.Request, *fixture.Cache) *operator.Result {
	return func(_ *operator.Request, cache *fixture.Cache) *operator.Result {
		var result *operator.Result
		for _, region := range regionsOf(cache) {
			objs := []client.Object{page(cache)}
			if withDeployment && region == "eu-1" {
				objs = append(objs, web(cache))
			}
			if result == nil {
				result = operator.To(region, objs...)
			} else {
				result.To(region, objs...)
			}
		}
		if result == nil {
			return operator.To("eu-1")
		}

		return result
	}
}

func regionalCaches(t *testing.T, withDeployment bool, members ...string) *operatortest.Cluster {
	t.Helper()
	opts := make([]operatortest.Option, len(members))
	for i, name := range members {
		opts[i] = operatortest.WithMember(name)
	}

	return operatortest.New(t, operator.Options{
		Resources: fixture.Resources,
		Name:      "caches",
		Group:     fixture.GroupVersion.Group,
		Controllers: func(c *operator.Router, _ *operator.Config) {
			c.Reconcile(rollout(withDeployment)).Members().OwnsInMembers[corev1.ConfigMap]().OwnsInMembers[appsv1.Deployment]()
		},
	}, opts...)
}

func regionalCache(regions, title string) *fixture.Cache {
	cache := namedCache("web")
	cache.Annotations = map[string]string{"regions": regions, "title": title}

	return cache
}

func TestAnObjectIsAppliedInEachMemberTheResultNames(t *testing.T) {
	cluster := regionalCaches(t, false, "eu-1", "us-1")

	cluster.Create(regionalCache("eu-1,us-1", "hello"))

	for _, name := range []string{"eu-1", "us-1"} {
		got := cluster.Member(name).Get[corev1.ConfigMap]("page")
		if got.Data["title"] != "hello" {
			t.Fatalf("%s: data = %v", name, got.Data)
		}
		if len(got.OwnerReferences) != 0 {
			t.Fatalf("%s: owner references across clusters: %v", name, got.OwnerReferences)
		}
	}
	cluster.AssertMissing[corev1.ConfigMap]("page")
}

func TestAMemberObjectCarriesTheIdentityOfItsSubject(t *testing.T) {
	cluster := regionalCaches(t, false, "eu-1")
	cluster.Create(regionalCache("eu-1", "hello"))

	got := cluster.Member("eu-1").Get[corev1.ConfigMap]("page")
	cache := cluster.Get[fixture.Cache]("web")

	prefix := fixture.GroupVersion.Group + "/subject-"
	if got.Labels[prefix+"uid"] != string(cache.UID) {
		t.Fatalf("labels = %v, want the uid %s", got.Labels, cache.UID)
	}
	want := map[string]string{
		prefix + "group":     fixture.GroupVersion.Group,
		prefix + "kind":      "Cache",
		prefix + "namespace": cache.Namespace,
		prefix + "name":      "web",
	}
	for key, value := range want {
		if got.Annotations[key] != value {
			t.Fatalf("annotation %s = %q, want %q", key, got.Annotations[key], value)
		}
	}
}

func TestAMemberLosesTheObjectsOfAResultThatNoLongerNamesIt(t *testing.T) {
	cluster := regionalCaches(t, false, "eu-1", "us-1")
	cluster.Create(regionalCache("eu-1,us-1", "hello"))
	cluster.Member("us-1").AssertExists[corev1.ConfigMap]("page")

	cluster.Update[fixture.Cache]("web", func(s *fixture.Cache) { s.Annotations["regions"] = "eu-1" })

	cluster.Member("us-1").AssertMissing[corev1.ConfigMap]("page")
	cluster.Member("eu-1").AssertExists[corev1.ConfigMap]("page")
}

func TestKeepStopsTheMembersFromLosingObjects(t *testing.T) {
	handler := func(_ *operator.Request, cache *fixture.Cache) *operator.Result {
		cache.Status.Seen = cache.Annotations["title"]
		result := operator.To("eu-1", page(cache))
		if cache.Annotations["title"] == "first" {
			result.To("us-1", page(cache))
		}

		return result.Keep()
	}
	cluster := operatortest.New(t, operator.Options{
		Resources: fixture.Resources,
		Name:      "caches",
		Group:     fixture.GroupVersion.Group,
		Controllers: func(c *operator.Router, _ *operator.Config) {
			c.Reconcile(handler).Members().OwnsInMembers[corev1.ConfigMap]()
		},
	}, operatortest.WithMember("eu-1"), operatortest.WithMember("us-1"))
	cluster.Create(regionalCache("eu-1", "first"))
	cluster.Member("us-1").AssertExists[corev1.ConfigMap]("page")

	cluster.Update[fixture.Cache]("web", func(s *fixture.Cache) { s.Annotations["title"] = "changed" })

	cluster.AssertThat[fixture.Cache]("web", "the new title seen", func(s *fixture.Cache) bool { return s.Status.Seen == "changed" })
	cluster.Member("us-1").AssertExists[corev1.ConfigMap]("page")
}

func TestReadyCoversTheObjectsOfEveryMember(t *testing.T) {
	cluster := regionalCaches(t, false, "eu-1", "us-1")

	cluster.Create(regionalCache("eu-1,us-1", "hello"))

	cluster.AssertCondition[fixture.Cache]("web", "Ready", metav1.ConditionTrue, "Ready")
	cluster.AssertThat[fixture.Cache]("web", "the 2 member objects counted", func(s *fixture.Cache) bool {
		return strings.Contains(readyMessage(s), "2 applied objects")
	})
}

func TestAMemberObjectThatIsNotCurrentMakesTheSubjectNotReadyAndNamesTheMember(t *testing.T) {
	cluster := regionalCaches(t, true, "eu-1", "us-1")

	cluster.Create(regionalCache("eu-1,us-1", "hello"))

	cluster.AssertCondition[fixture.Cache]("web", "Ready", metav1.ConditionFalse, "Progressing")
	cluster.AssertThat[fixture.Cache]("web", "the member in the message", func(s *fixture.Cache) bool {
		message := readyMessage(s)

		return strings.Contains(message, "member eu-1") && !strings.Contains(message, "member us-1")
	})
}

func TestAMemberThatNoSecretDescribesGivesNotReadyAndTheOthersStillGetTheirObjects(t *testing.T) {
	cluster := regionalCaches(t, false, "eu-1")

	cluster.Create(regionalCache("eu-1,nowhere", "hello"))

	cluster.AssertCondition[fixture.Cache]("web", "Ready", metav1.ConditionFalse, "MemberUnknown")
	cluster.AssertThat[fixture.Cache]("web", "the member in the message", func(s *fixture.Cache) bool {
		return strings.Contains(readyMessage(s), "member nowhere")
	})
	cluster.Member("eu-1").AssertExists[corev1.ConfigMap]("page")
}

func TestAnUnreachableMemberGivesNotReadyAndTheOthersStillGetTheirObjects(t *testing.T) {
	cluster := regionalCaches(t, false, "eu-1", "us-1")
	cluster.Create(regionalCache("eu-1,us-1", "hello"))
	cluster.AssertCondition[fixture.Cache]("web", "Ready", metav1.ConditionTrue)

	cluster.Member("us-1").Stop()
	cluster.Update[fixture.Cache]("web", func(s *fixture.Cache) { s.Annotations["title"] = "changed" })

	cluster.AssertCondition[fixture.Cache]("web", "Ready", metav1.ConditionFalse, "MemberUnreachable")
	cluster.AssertThat[fixture.Cache]("web", "the member in the message", func(s *fixture.Cache) bool {
		return strings.Contains(readyMessage(s), "member us-1")
	})
	cluster.Member("eu-1").AssertThat[corev1.ConfigMap]("page", "the new title", func(c *corev1.ConfigMap) bool { return c.Data["title"] == "changed" })
}

func TestDeletingTheSubjectDeletesItsObjectsInEveryMember(t *testing.T) {
	cluster := regionalCaches(t, false, "eu-1", "us-1")
	cluster.Create(regionalCache("eu-1,us-1", "hello"))
	cluster.Member("eu-1").AssertExists[corev1.ConfigMap]("page")
	cluster.Member("us-1").AssertExists[corev1.ConfigMap]("page")

	cluster.Delete[fixture.Cache]("web")

	cluster.Member("eu-1").AssertMissing[corev1.ConfigMap]("page")
	cluster.Member("us-1").AssertMissing[corev1.ConfigMap]("page")
	cluster.AssertMissing[fixture.Cache]("web")
}

func TestASubjectThatNeverAppliedToAMemberHasNoFinalizer(t *testing.T) {
	cluster := regionalCaches(t, false, "eu-1")

	cluster.Create(namedCache("quiet"))

	cluster.AssertCondition[fixture.Cache]("quiet", "Ready", metav1.ConditionTrue)
	cluster.AssertThat[fixture.Cache]("quiet", "no finalizer", func(s *fixture.Cache) bool { return len(s.Finalizers) == 0 })
}

func TestTheSubjectLosesItsFinalizerWhenNoMemberHoldsItsObjects(t *testing.T) {
	cluster := regionalCaches(t, false, "eu-1")
	cluster.Create(regionalCache("eu-1", "hello"))
	cluster.AssertThat[fixture.Cache]("web", "the finalizer", func(s *fixture.Cache) bool { return len(s.Finalizers) == 1 })

	cluster.Update[fixture.Cache]("web", func(s *fixture.Cache) { s.Annotations["regions"] = "" })

	cluster.Member("eu-1").AssertMissing[corev1.ConfigMap]("page")
	cluster.AssertThat[fixture.Cache]("web", "no finalizer", func(s *fixture.Cache) bool { return len(s.Finalizers) == 0 })
}

func TestChangingAnAppliedObjectInAMemberReconcilesTheSubject(t *testing.T) {
	cluster := regionalCaches(t, false, "eu-1")
	cluster.Create(regionalCache("eu-1", "hello"))
	cluster.Member("eu-1").AssertExists[corev1.ConfigMap]("page")

	cluster.Member("eu-1").Update[corev1.ConfigMap]("page", func(c *corev1.ConfigMap) { c.Data["title"] = "drifted" })

	cluster.Member("eu-1").AssertThat[corev1.ConfigMap]("page", "the title applied again", func(c *corev1.ConfigMap) bool { return c.Data["title"] == "hello" })
}

func TestAnObjectInAMemberThatTheSubjectDoesNotOwnIsNotOverwritten(t *testing.T) {
	var runs atomic.Int32
	counted := func(r *operator.Request, cache *fixture.Cache) *operator.Result {
		runs.Add(1)

		return rollout(false)(r, cache)
	}
	cluster := operatortest.New(t, operator.Options{
		Resources: fixture.Resources,
		Name:      "caches",
		Group:     fixture.GroupVersion.Group,
		Controllers: func(c *operator.Router, _ *operator.Config) {
			c.Reconcile(counted).Members().OwnsInMembers[corev1.ConfigMap]()
		},
	}, operatortest.WithMember("eu-1"))
	foreign := &corev1.ConfigMap{Name: "page", Namespace: cluster.Namespace(), Data: map[string]string{"title": "mine"}}
	if err := cluster.Member("eu-1").Client().Create(t.Context(), foreign); err != nil {
		t.Fatal(err)
	}

	cluster.Create(regionalCache("eu-1", "hello"))

	cluster.AssertCondition[fixture.Cache]("web", "Ready", metav1.ConditionFalse, "MemberApplyFailed")
	if got := runs.Load(); got < 1 {
		t.Fatalf("runs = %d", got)
	}
	if got := cluster.Member("eu-1").Get[corev1.ConfigMap]("page"); got.Data["title"] != "mine" {
		t.Fatalf("data = %v", got.Data)
	}
	cluster.AssertThat[fixture.Cache]("web", "the conflict in the message", func(s *fixture.Cache) bool {
		return strings.Contains(readyMessage(s), "member eu-1") && strings.Contains(readyMessage(s), operator.ErrOwnershipConflict.Error())
	})
}

func TestTheRequestListsTheMembersSorted(t *testing.T) {
	var got []string
	handler := func(r *operator.Request, _ *fixture.Cache) *operator.Result {
		got = r.Members()

		return operator.Apply()
	}
	cluster := operatortest.New(t, operator.Options{
		Resources: fixture.Resources,
		Name:      "caches",
		Group:     fixture.GroupVersion.Group,
		Controllers: func(c *operator.Router, _ *operator.Config) {
			c.Reconcile(handler).Members().OwnsInMembers[corev1.ConfigMap]()
		},
	}, operatortest.WithMember("us-1"), operatortest.WithMember("eu-1"))

	cluster.Create(namedCache("web"))

	cluster.AssertCondition[fixture.Cache]("web", "Ready", metav1.ConditionTrue)
	if diff := cmp.Diff([]string{"eu-1", "us-1"}, got); diff != "" {
		t.Fatalf("members (-want +got):\n%s", diff)
	}
}

func TestAboutListsTheMembers(t *testing.T) {
	cluster := regionalCaches(t, false, "us-1", "eu-1")
	cluster.Create(namedCache("web"))
	cluster.AssertCondition[fixture.Cache]("web", "Ready", metav1.ConditionTrue)

	cluster.Operator().Command("about").AssertSuccess().AssertRow("Members", "eu-1, us-1")
}

func TestBuildWritesTheRoleAMemberKubeconfigNeeds(t *testing.T) {
	cluster := regionalCaches(t, false)
	dir := inTempProject(t)

	cluster.Operator().Command("build").AssertSuccess()

	data, err := os.ReadFile(filepath.Join(dir, "deploy/rbac/member-role.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	docs := documents(t, string(data))
	if len(docs) != 1 || docs[0].GetKind() != "ClusterRole" || docs[0].GetName() != "caches-member" {
		t.Fatalf("documents:\n%s", data)
	}
	rules, _, err := unstructured.NestedSlice(docs[0].Object, "rules")
	if err != nil {
		t.Fatal(err)
	}
	crud := []any{"get", "list", "watch", "create", "update", "patch", "delete"}
	got := make([]string, len(rules))
	for i, raw := range rules {
		rule := raw.(map[string]any)
		got[i] = fmt.Sprint(rule["apiGroups"], rule["resources"])
		if diff := cmp.Diff(crud, rule["verbs"]); diff != "" {
			t.Fatalf("verbs (-want +got):\n%s", diff)
		}
	}
	if diff := cmp.Diff([]string{"[] [configmaps]", "[apps] [deployments]"}, got); diff != "" {
		t.Fatalf("member rules (-want +got):\n%s", diff)
	}
}

func regionalOptions() operator.Options {
	return operator.Options{
		Resources: fixture.Resources,
		Name:      "caches",
		Group:     fixture.GroupVersion.Group,
		Controllers: func(c *operator.Router, _ *operator.Config) {
			c.Reconcile(rollout(false)).Members().OwnsInMembers[corev1.ConfigMap]().OwnsInMembers[appsv1.Deployment]()
		},
	}
}

func TestBuildGivesTheOperatorSecretsOnlyInItsOwnNamespaceAndOnlyWithMembers(t *testing.T) {
	plain := operatortest.New(t, cacheOptions())
	dir := inTempProject(t)
	plain.Operator().Command("build").AssertSuccess()
	plainRole, err := os.ReadFile(filepath.Join(dir, "deploy/rbac/role.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(plainRole), "secrets") {
		t.Fatalf("an operator without members reads secrets:\n%s", plainRole)
	}

	with := cacheOptions()
	with.Controllers = func(c *operator.Router, _ *operator.Config) {
		c.Reconcile(fixture.Reconcile).Owns[appsv1.StatefulSet]().Members()
	}
	dir = inTempProject(t)
	operatortest.New(t, with).Operator().Command("build").AssertSuccess()
	withRole, err := os.ReadFile(filepath.Join(dir, "deploy/rbac/role.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	docs := documents(t, string(withRole))
	if diff := cmp.Diff([]string{"ClusterRole", "Role"}, kinds(docs)); diff != "" {
		t.Fatalf("kinds (-want +got):\n%s", diff)
	}
	if docs[1].GetName() != "caches-members" || docs[1].GetNamespace() != "caches" || strings.Contains(documentOf(t, docs[0]), "secrets") {
		t.Fatalf("role:\n%s", withRole)
	}
}

func documentOf(t *testing.T, doc interface{ MarshalJSON() ([]byte, error) }) string {
	t.Helper()
	data, err := doc.MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}

	return string(data)
}

func TestAnOperatorWithoutMembersKeepsItsBuildOutputAndItsAbout(t *testing.T) {
	cluster := operatortest.New(t, cacheOptions())
	dir := inTempProject(t)

	cluster.Operator().Command("build").AssertSuccess()

	want := []string{
		"crds/caches.cache.example.com.yaml", "crds/cachesettings.cache.example.com.yaml",
		"operator/bindings.yaml", "operator/deployment.yaml", "operator/serviceaccount.yaml",
		"rbac/role.yaml", "settings/cluster.yaml",
	}
	if diff := cmp.Diff(want, listing(t, filepath.Join(dir, "deploy"))); diff != "" {
		t.Fatalf("files (-want +got):\n%s", diff)
	}
	if out := cluster.Operator().Command("about").AssertSuccess(); strings.Contains(out.Stdout, "Members") {
		t.Fatalf("about:\n%s", out.Stdout)
	}
	rules, err := operator.Rules(cacheOptions())
	if err != nil {
		t.Fatal(err)
	}
	for _, rule := range rules {
		if slices.Contains(rule.Resources, "secrets") {
			t.Fatalf("rules read secrets: %v", rule)
		}
	}
}

func TestAReconcileTestSeesTheObjectsAppliedToEachMember(t *testing.T) {
	cache := regionalCache("eu-1,us-1", "hello")
	cache.Namespace = "tenant"

	outcome := operatortest.Reconcile(t, rollout(false), cache)

	for _, member := range []string{"eu-1", "us-1"} {
		if got := outcome.AppliedTo[corev1.ConfigMap](member, "page"); got.Data["title"] != "hello" {
			t.Fatalf("%s: data = %v", member, got.Data)
		}
	}
}

func localOrMembers(_ *operator.Request, cache *fixture.Cache) *operator.Result {
	switch cache.Annotations["mode"] {
	case "local":
		return operator.Apply()
	case "wait":
		cache.Status.Seen = "waited"

		return operator.RequeueAfter(time.Hour)
	}

	return operator.To("eu-1", page(cache))
}

func modalCaches(t *testing.T) *operatortest.Cluster {
	t.Helper()

	return operatortest.New(t, operator.Options{
		Resources: fixture.Resources,
		Name:      "caches",
		Group:     fixture.GroupVersion.Group,
		Controllers: func(c *operator.Router, _ *operator.Config) {
			c.Reconcile(localOrMembers).Members().OwnsInMembers[corev1.ConfigMap]()
		},
	}, operatortest.WithMember("eu-1"))
}

func TestAnApplyThatNamesNoMemberDeletesTheObjectsOfEveryMember(t *testing.T) {
	cluster := modalCaches(t)
	cluster.Create(regionalCache("", "hello"))
	cluster.Member("eu-1").AssertExists[corev1.ConfigMap]("page")

	cluster.Update[fixture.Cache]("web", func(s *fixture.Cache) { s.Annotations["mode"] = "local" })

	cluster.Member("eu-1").AssertMissing[corev1.ConfigMap]("page")
	cluster.AssertThat[fixture.Cache]("web", "no finalizer", func(s *fixture.Cache) bool { return len(s.Finalizers) == 0 })
}

func TestAResultWithNeitherApplyNorToLeavesTheMemberObjects(t *testing.T) {
	cluster := modalCaches(t)
	cluster.Create(regionalCache("", "hello"))
	cluster.Member("eu-1").AssertExists[corev1.ConfigMap]("page")

	cluster.Update[fixture.Cache]("web", func(s *fixture.Cache) { s.Annotations["mode"] = "wait" })

	cluster.AssertThat[fixture.Cache]("web", "the wait seen", func(s *fixture.Cache) bool { return s.Status.Seen == "waited" })
	cluster.Member("eu-1").AssertExists[corev1.ConfigMap]("page")
	cluster.AssertThat[fixture.Cache]("web", "its finalizer", func(s *fixture.Cache) bool { return len(s.Finalizers) == 1 })
}

func TestDeletingTheSubjectWaitsForAnUnreachableMemberAndFinishesWhenItIsBack(t *testing.T) {
	cluster := regionalCaches(t, false, "eu-1", "us-1")
	cluster.Create(regionalCache("eu-1,us-1", "hello"))
	cluster.Member("us-1").AssertExists[corev1.ConfigMap]("page")
	cluster.Member("us-1").Disconnect()
	cluster.Update[fixture.Cache]("web", func(s *fixture.Cache) { s.Annotations["title"] = "changed" })
	cluster.AssertCondition[fixture.Cache]("web", "Ready", metav1.ConditionFalse, "MemberUnreachable")

	cluster.Delete[fixture.Cache]("web")

	cluster.Member("eu-1").AssertMissing[corev1.ConfigMap]("page")
	cluster.AssertThat[fixture.Cache]("web", "to wait while deleted", func(s *fixture.Cache) bool { return s.DeletionTimestamp != nil && len(s.Finalizers) == 1 })
	cluster.Member("us-1").AssertExists[corev1.ConfigMap]("page")

	cluster.Member("us-1").Reconnect()

	cluster.Member("us-1").AssertMissing[corev1.ConfigMap]("page")
	cluster.AssertMissing[fixture.Cache]("web")
}

func relabel(cluster *operatortest.Cluster, secret *corev1.Secret, label, value string) {
	cluster.Update[corev1.Secret](secret.Name, func(s *corev1.Secret) { s.Labels[label] = value })
}

func memberLabel() string { return fixture.GroupVersion.Group + "/member" }

func TestARelabelledMemberSecretMakesTheMemberUnknownAndKeepsItsObjects(t *testing.T) {
	cluster := regionalCaches(t, false, "eu-1")
	cluster.Create(regionalCache("eu-1", "hello"))
	cluster.AssertCondition[fixture.Cache]("web", "Ready", metav1.ConditionTrue)
	secret := cluster.Member("eu-1").Secret()

	relabel(cluster, secret, memberLabel(), "eu-9")

	cluster.AssertCondition[fixture.Cache]("web", "Ready", metav1.ConditionFalse, "MemberUnknown")
	cluster.Member("eu-1").AssertExists[corev1.ConfigMap]("page")
	cluster.AssertThat[fixture.Cache]("web", "its finalizer", func(s *fixture.Cache) bool { return len(s.Finalizers) == 1 })

	relabel(cluster, secret, memberLabel(), "eu-1")

	cluster.AssertCondition[fixture.Cache]("web", "Ready", metav1.ConditionTrue)
}

func TestTwoSecretsForOneClusterDoNotMakeTheMembersDeleteEachOthersObjects(t *testing.T) {
	cluster := regionalCaches(t, false, "eu-1")
	cluster.Create(regionalCache("eu-1", "hello"))
	before := cluster.Member("eu-1").Get[corev1.ConfigMap]("page").UID
	alias := cluster.Member("eu-1").Secret()
	alias.Name = "member-alias"
	alias.ResourceVersion = ""
	alias.Labels[memberLabel()] = "alias"
	cluster.Create(alias)

	cluster.Update[fixture.Cache]("web", func(s *fixture.Cache) {
		s.Annotations["title"] = "again"
		s.Annotations["regions"] = "eu-1,alias"
	})

	cluster.Member("eu-1").AssertThat[corev1.ConfigMap]("page", "the new title", func(c *corev1.ConfigMap) bool { return c.Data["title"] == "again" })
	cluster.AssertCondition[fixture.Cache]("web", "Ready", metav1.ConditionTrue)
	if got := cluster.Member("eu-1").Get[corev1.ConfigMap]("page").UID; got != before {
		t.Fatalf("the object was deleted and created again: uid %s, was %s", got, before)
	}
}

func TestAMemberSecretThatIsDeletedAndCreatedAgainOrphansNothing(t *testing.T) {
	cluster := modalCaches(t)
	cluster.Create(regionalCache("", "hello"))
	cluster.Member("eu-1").AssertExists[corev1.ConfigMap]("page")
	secret := cluster.Member("eu-1").Secret()
	secret.ResourceVersion = ""
	if err := cluster.Client().Delete(t.Context(), secret.DeepCopy()); err != nil {
		t.Fatal(err)
	}

	cluster.Update[fixture.Cache]("web", func(s *fixture.Cache) { s.Annotations["mode"] = "local" })

	cluster.AssertCondition[fixture.Cache]("web", "Ready", metav1.ConditionFalse, "MemberUnknown")
	cluster.Member("eu-1").AssertExists[corev1.ConfigMap]("page")
	cluster.AssertThat[fixture.Cache]("web", "its finalizer", func(s *fixture.Cache) bool { return len(s.Finalizers) == 1 })

	cluster.Create(secret)

	cluster.Member("eu-1").AssertMissing[corev1.ConfigMap]("page")
	cluster.AssertThat[fixture.Cache]("web", "no finalizer", func(s *fixture.Cache) bool { return len(s.Finalizers) == 0 })
}

func TestASubjectCreatedAgainWithTheSameNameOwnsItsObjectsInTheMember(t *testing.T) {
	cluster := regionalCaches(t, false, "eu-1")
	cluster.Create(regionalCache("eu-1", "first"))
	cluster.Member("eu-1").AssertExists[corev1.ConfigMap]("page")
	cluster.Delete[fixture.Cache]("web")
	cluster.AssertMissing[fixture.Cache]("web")
	cluster.Member("eu-1").AssertMissing[corev1.ConfigMap]("page")

	cluster.Create(regionalCache("eu-1", "second"))

	cache := cluster.Get[fixture.Cache]("web")
	cluster.Member("eu-1").AssertThat[corev1.ConfigMap]("page", "the identity of the new subject", func(c *corev1.ConfigMap) bool {
		return c.Data["title"] == "second" && c.Labels[fixture.GroupVersion.Group+"/subject-uid"] == string(cache.UID)
	})
}

func TestTwoSubjectsWithTheSameNameInTwoNamespacesKeepTheirOwnObjects(t *testing.T) {
	cluster := operatortest.New(t, regionalOptions(), operatortest.WithMember("eu-1"), operatortest.WithExtraNamespace())
	other := cluster.OtherNamespace()
	second := regionalCache("eu-1", "second")
	second.Namespace = other
	cluster.Create(regionalCache("eu-1", "first"))
	cluster.Create(second)
	cluster.Member("eu-1").AssertExists[corev1.ConfigMap]("page")
	cluster.Member("eu-1").GetIn[corev1.ConfigMap](other, "page")

	cluster.Delete[fixture.Cache]("web")

	cluster.Member("eu-1").AssertMissing[corev1.ConfigMap]("page")
	cluster.AssertMissing[fixture.Cache]("web")
	cluster.Member("eu-1").GetIn[corev1.ConfigMap](other, "page")
	if got := cluster.Member("eu-1").GetIn[corev1.ConfigMap](other, "page"); got.Data["title"] != "second" {
		t.Fatalf("data = %v", got.Data)
	}
}

func TestDeletingTheStoredSecretOfAMemberFallsBackToTheOtherSecretThatNamesIt(t *testing.T) {
	cluster := regionalCaches(t, false, "eu-1")
	cluster.Create(regionalCache("eu-1", "hello"))
	before := cluster.Member("eu-1").Get[corev1.ConfigMap]("page").UID
	stored := cluster.Member("eu-1").Secret()
	twin := stored.DeepCopy()
	twin.Name = "member-twin"
	twin.ResourceVersion = ""
	cluster.Create(twin)
	cluster.Update[corev1.Secret](twin.Name, func(s *corev1.Secret) { s.Annotations = map[string]string{"touched": "yes"} })
	cluster.Update[corev1.Secret](stored.Name, func(s *corev1.Secret) { s.Annotations = map[string]string{"touched": "yes"} })

	if err := cluster.Client().Delete(t.Context(), stored); err != nil {
		t.Fatal(err)
	}

	cluster.Update[fixture.Cache]("web", func(s *fixture.Cache) { s.Annotations["title"] = "after" })
	cluster.Member("eu-1").AssertThat[corev1.ConfigMap]("page", "the new title", func(c *corev1.ConfigMap) bool { return c.Data["title"] == "after" })
	cluster.AssertCondition[fixture.Cache]("web", "Ready", metav1.ConditionTrue)
	if got := cluster.Member("eu-1").Get[corev1.ConfigMap]("page").UID; got != before {
		t.Fatalf("the object was deleted and created again: uid %s, was %s", got, before)
	}
}

func TestATestCreatesUpdatesAndDeletesObjectsDirectlyInAMember(t *testing.T) {
	cluster := regionalCaches(t, false, "eu-1")
	member := cluster.Member("eu-1")

	member.Create(&corev1.ConfigMap{Name: "direct", Data: map[string]string{"mode": "a"}})
	member.Update[corev1.ConfigMap]("direct", func(cm *corev1.ConfigMap) { cm.Data["mode"] = "b" })
	member.AssertThat[corev1.ConfigMap]("direct", "mode b", func(cm *corev1.ConfigMap) bool { return cm.Data["mode"] == "b" })
	member.Delete[corev1.ConfigMap]("direct")

	member.AssertMissing[corev1.ConfigMap]("direct")
	cluster.AssertMissing[corev1.ConfigMap]("direct")
}

func TestATestWritesTheStatusOfAnObjectDirectlyInAMember(t *testing.T) {
	cluster := regionalCaches(t, true, "eu-1")
	cluster.Create(regionalCache("eu-1", "hello"))
	member := cluster.Member("eu-1")
	member.AssertExists[appsv1.Deployment]("web")

	member.UpdateStatus[appsv1.Deployment]("web", func(d *appsv1.Deployment) { d.Status.Replicas, d.Status.ReadyReplicas = 1, 1 })

	member.AssertThat[appsv1.Deployment]("web", "one ready replica", func(d *appsv1.Deployment) bool { return d.Status.ReadyReplicas == 1 })
}
