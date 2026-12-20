package operator

import (
	"slices"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func namesOf[T client.Object](objs []T) []string {
	var out []string
	for _, o := range objs {
		out = append(out, o.GetNamespace()+"/"+o.GetName())
	}
	slices.Sort(out)

	return out
}

func secretsInThreeNamespaces() []client.Object {
	return []client.Object{secretIn("cache", "own"), secretIn("blue", "one"), secretIn("green", "two")}
}

func TestAListInAllNamespacesSeesEveryNamespaceFromANamespacedSubject(t *testing.T) {
	r := NewRequest(sessions()).Reading(secretsInThreeNamespaces()...)

	got, err := r.List[corev1.Secret](nil, InAllNamespaces())

	if want := []string{"blue/one", "cache/own", "green/two"}; err != nil || !slices.Equal(namesOf(got), want) {
		t.Fatalf("got %v, err %v, want %v", namesOf(got), err, want)
	}
}

func TestAListWithoutInAllNamespacesSeesOnlyTheNamespaceOfTheSubject(t *testing.T) {
	r := NewRequest(sessions()).Reading(secretsInThreeNamespaces()...)

	got, err := r.List[corev1.Secret](nil)

	if want := []string{"cache/own"}; err != nil || !slices.Equal(namesOf(got), want) {
		t.Fatalf("got %v, err %v, want %v", namesOf(got), err, want)
	}
}

func TestInAllNamespacesAfterInReadsEveryNamespaceAndInAfterItReadsOne(t *testing.T) {
	r := NewRequest(sessions()).Reading(secretsInThreeNamespaces()...)

	all, _ := r.List[corev1.Secret](nil, In("blue"), InAllNamespaces())
	one, _ := r.List[corev1.Secret](nil, InAllNamespaces(), In("blue"))

	if len(all) != 3 || !slices.Equal(namesOf(one), []string{"blue/one"}) {
		t.Fatalf("all = %v, one = %v", namesOf(all), namesOf(one))
	}
}

func TestListByInAllNamespacesSeesEveryNamespace(t *testing.T) {
	r := NewRequest(sessions()).Reading(secretsInThreeNamespaces()...).
		ReadingIndex[corev1.Secret]("kind", func(*corev1.Secret) []string { return []string{"token"} })

	got, err := r.ListBy[corev1.Secret]("kind", "token", InAllNamespaces())

	if err != nil || len(got) != 3 {
		t.Fatalf("got %v, err %v", namesOf(got), err)
	}
}

func TestAClusterScopedSubjectListsEveryNamespaceWithOrWithoutTheOption(t *testing.T) {
	r := NewRequest(&corev1.Namespace{Name: "team"}).Reading(secretsInThreeNamespaces()...)

	plain, _ := r.List[corev1.Secret](nil)
	all, _ := r.List[corev1.Secret](nil, InAllNamespaces())

	if len(plain) != 3 || len(all) != 3 {
		t.Fatalf("plain = %d, all = %d", len(plain), len(all))
	}
}

func TestGetWithInAllNamespacesIsAnErrorThatNamesTheOption(t *testing.T) {
	r := NewRequest(sessions()).Reading(secretsInThreeNamespaces()...)

	got, err := r.Get[corev1.Secret]("own", InAllNamespaces())

	if got != nil || err == nil || !strings.Contains(err.Error(), "InAllNamespaces") {
		t.Fatalf("got %v, err %v", got, err)
	}
	if _, err := r.Require[corev1.Secret]("own", InAllNamespaces()); err == nil {
		t.Fatal("Require accepted InAllNamespaces")
	}
	if r.Exists[corev1.Secret]("own", InAllNamespaces()) || r.firstErr() == nil {
		t.Fatal("Exists accepted InAllNamespaces")
	}
}

func TestKindReadsTakeInAllNamespacesOnlyForTheList(t *testing.T) {
	gvk := schema.GroupVersionKind{Group: "k3k.io", Version: "v1beta1", Kind: "Cluster"}
	r := NewRequest(sessions()).Reading(unstructuredIn(gvk, "cache", "own"), unstructuredIn(gvk, "blue", "one"))

	items, err := r.ListKind(gvk, nil, InAllNamespaces())
	_, getErr := r.GetKind(gvk, "own", InAllNamespaces())

	if err != nil || len(items) != 2 || getErr == nil || !strings.Contains(getErr.Error(), "InAllNamespaces") {
		t.Fatalf("items = %d, err = %v, getErr = %v", len(items), err, getErr)
	}
}

func unstructuredIn(gvk schema.GroupVersionKind, namespace, name string) *unstructured.Unstructured {
	u := &unstructured.Unstructured{}
	u.SetGroupVersionKind(gvk)
	u.SetNamespace(namespace)
	u.SetName(name)

	return u
}

func TestLogsWithInAllNamespacesIsAnErrorThatNamesTheOption(t *testing.T) {
	r := NewRequestWithContext(WithLogs(t.Context(), &recordedLogs{}), sessions())

	_, err := r.Logs("web-0", InAllNamespaces())

	if err == nil || !strings.Contains(err.Error(), "InAllNamespaces") {
		t.Fatalf("err = %v", err)
	}
}

func TestMemberLogsWithInAllNamespacesIsAnErrorThatNamesTheOption(t *testing.T) {
	r := NewRequest(sessions()).ReadingIn("eu-1")

	_, err := r.Member("eu-1").Logs("web-0", InAllNamespaces())

	if err == nil || !strings.Contains(err.Error(), "InAllNamespaces") {
		t.Fatalf("err = %v", err)
	}
}

func TestMemberListInAllNamespacesSeesEveryNamespaceOfTheMember(t *testing.T) {
	r := NewRequest(sessions()).ReadingIn("eu-1", secretsInThreeNamespaces()...)

	got, err := r.Member("eu-1").List[corev1.Secret](nil, InAllNamespaces())

	if want := []string{"blue/one", "cache/own", "green/two"}; err != nil || !slices.Equal(namesOf(got), want) {
		t.Fatalf("got %v, err %v, want %v", namesOf(got), err, want)
	}
}
