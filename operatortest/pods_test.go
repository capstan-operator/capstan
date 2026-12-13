package operatortest_test

import (
	"strings"
	"sync/atomic"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/operatortest"
	"github.com/capstan-operator/capstan/operatortest/internal/fixture"
)

type podReader interface {
	PodsOf(client.Object) ([]corev1.Pod, error)
}

func webDeployment(namespace string) *appsv1.Deployment {
	return &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: "web"},
		Spec: appsv1.DeploymentSpec{Selector: &metav1.LabelSelector{
			MatchLabels: map[string]string{"app": "web"},
			MatchExpressions: []metav1.LabelSelectorRequirement{
				{Key: "tier", Operator: metav1.LabelSelectorOpIn, Values: []string{"a", "b"}},
			},
		}},
	}
}

func webPod(namespace, name, tier string) *corev1.Pod {
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: name, Labels: map[string]string{"app": "web", "tier": tier}},
		Spec:       corev1.PodSpec{Containers: []corev1.Container{{Name: "web", Image: "web"}}},
	}
}

func podNamesProbe(namespace *atomic.Value, from func(*operator.Request) podReader) func(*operator.Request) (string, error) {
	return func(r *operator.Request) (string, error) {
		ns, _ := namespace.Load().(string)
		pods, err := from(r).PodsOf(webDeployment(ns))
		if err != nil {
			return "", err
		}
		names := make([]string, len(pods))
		for i, p := range pods {
			names[i] = p.Name
		}

		return strings.Join(names, ","), nil
	}
}

func TestPodsOfReadsTheMatchingPodsOfTheHubInTheNamespaceOfTheWorkload(t *testing.T) {
	var ns atomic.Value
	cluster := reading(t, podNamesProbe(&ns, func(r *operator.Request) podReader { return r }),
		func(b *operator.Binding) *operator.Binding { return b.Watches[corev1.Pod]() },
		operatortest.WithExtraNamespace())
	cluster.Create(webPod("", "web-b", "b"))
	cluster.Create(webPod("", "web-a", "a"))
	cluster.Create(webPod("", "web-c", "c"))
	if err := cluster.Client().Create(t.Context(), webPod(cluster.OtherNamespace(), "web-elsewhere", "a")); err != nil {
		t.Fatal(err)
	}

	ns.Store(cluster.Namespace())
	cluster.Create(namedCache("web"))

	probeOut(t, cluster, "web-a,web-b")
}

func TestPodsOfWithoutDeclaringPodsIsRefusedAndNamesTheKind(t *testing.T) {
	var ns atomic.Value
	cluster := reading(t, podNamesProbe(&ns, func(r *operator.Request) podReader { return r }),
		func(b *operator.Binding) *operator.Binding { return b })

	ns.Store(cluster.Namespace())
	cluster.Create(namedCache("web"))

	probeMessage(t, cluster, "*v1.Pod", "not declared")
}

func TestPodsOfAMemberReadsTheMatchingPodsOfThatMemberOnly(t *testing.T) {
	var ns atomic.Value
	cluster := reading(t, podNamesProbe(&ns, func(r *operator.Request) podReader { return r.Member("eu-1") }),
		func(b *operator.Binding) *operator.Binding { return b.WatchesInMembers[corev1.Pod]() },
		operatortest.WithMember("eu-1"), operatortest.WithMember("us-1"), operatortest.WithExtraNamespace())
	inMember(t, cluster, "eu-1", webPod("", "web-b", "b"))
	inMember(t, cluster, "eu-1", webPod("", "web-a", "a"))
	inMember(t, cluster, "eu-1", webPod("", "web-c", "c"))
	inMember(t, cluster, "us-1", webPod("", "web-us", "a"))
	if err := cluster.Member("eu-1").Client().Create(t.Context(), webPod(cluster.OtherNamespace(), "web-elsewhere", "a")); err != nil {
		t.Fatal(err)
	}

	ns.Store(cluster.Namespace())
	cluster.Create(namedCache("web"))

	probeOut(t, cluster, "web-a,web-b")
}

func TestPodsOfAMemberWithoutDeclaringPodsInMembersIsRefusedAndNamesTheMember(t *testing.T) {
	var ns atomic.Value
	cluster := reading(t, podNamesProbe(&ns, func(r *operator.Request) podReader { return r.Member("eu-1") }),
		func(b *operator.Binding) *operator.Binding { return b.ReadsInMembers[corev1.ConfigMap]() },
		operatortest.WithMember("eu-1"))

	ns.Store(cluster.Namespace())
	cluster.Create(namedCache("web"))

	probeMessage(t, cluster, "member eu-1: *v1.Pod is not declared on the controller, add ReadsInMembers")
}

func ownedProbeCluster(t *testing.T, declare func(*operator.Binding) *operator.Binding) *operatortest.Cluster {
	t.Helper()
	handler := func(r *operator.Request, _ *fixture.Cache) *operator.Result {
		seen := "none"
		got, err := r.Member("eu-1").Owned[corev1.ConfigMap]()
		if err != nil {
			return operator.NotReady("ProbeFailed", err)
		}
		if got != nil {
			seen = got.Name + "=" + got.Data["v"]
		}

		return operator.Apply(&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "probe"}, Data: map[string]string{"out": seen}}).
			To("eu-1", &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "page"}, Data: map[string]string{"v": "1"}}).
			To("us-1", &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "page-us"}, Data: map[string]string{"v": "2"}})
	}

	return operatortest.New(t, operator.Options{
		Name:  "caches",
		Group: fixture.GroupVersion.Group,
		Controllers: func(c *operator.Router, _ *operator.Config) {
			declare(c.Reconcile(handler).Members().Owns[corev1.ConfigMap]())
		},
	}, operatortest.WithMember("eu-1"), operatortest.WithMember("us-1"))
}

func TestOwnedInAMemberReturnsTheObjectTheSubjectAppliedThereAndNilBeforeIt(t *testing.T) {
	cluster := ownedProbeCluster(t, func(b *operator.Binding) *operator.Binding { return b.OwnsInMembers[corev1.ConfigMap]() })
	inMember(t, cluster, "eu-1", &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "aaa-stranger"}, Data: map[string]string{"v": "0"}})

	cluster.Create(namedCache("web"))

	probeOut(t, cluster, "page=1")
}

func TestOwnedInAMemberOfAKindNotDeclaredWithOwnsInMembersIsRefusedAndNamesTheMember(t *testing.T) {
	cluster := ownedProbeCluster(t, func(b *operator.Binding) *operator.Binding { return b.OwnsInMembers[corev1.Secret]() })

	cluster.Create(namedCache("web"))

	probeMessage(t, cluster, "member eu-1: *v1.ConfigMap is not declared on the controller, add OwnsInMembers")
}
