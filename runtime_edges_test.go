package operator

import (
	"context"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"strings"
	"sync"
	"testing"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	"github.com/capstan-operator/capstan/internal/scope"
)

func TestConcurrentReadsOfOneRunDoNotRaceOnTheSeenSet(t *testing.T) {
	tracker := newReadTracker()
	run := tracker.begin(types.NamespacedName{Namespace: "ns", Name: "alpha"})
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			member := run.in("eu-" + string(rune('a'+i)))
			for range 200 {
				member.get(&corev1.Secret{}, "ns", "creds")
				run.list(&corev1.ConfigMap{}, "ns")
			}
		})
	}
	wg.Wait()
	run.finish()

	if got := subjectsOf(tracker.readersOf(&corev1.ConfigMap{Namespace: "ns", Name: "any"})); len(got) != 1 {
		t.Fatalf("readers = %v", got)
	}
}

func TestPodsOfNilWorkloadIsAnErrorEvenWhenTheRunIsTraced(t *testing.T) {
	r := NewRequest(&corev1.ConfigMap{Namespace: "caches", Name: "web"})
	r.trace = &traceRun{}

	if _, err := r.PodsOf(nil); err == nil {
		t.Fatal("PodsOf(nil) returned no error")
	}
}

func TestAWorkloadIsNilOnlyWhenItIsNilOrANilPointer(t *testing.T) {
	if !isNilWorkload(nil) || !isNilWorkload((*corev1.Pod)(nil)) || isNilWorkload(&corev1.Pod{}) {
		t.Fatal("isNilWorkload gave a wrong answer")
	}
}

func TestSubjectsPatchingOneObjectUseDifferentFieldManagers(t *testing.T) {
	a := &corev1.ConfigMap{Namespace: "ns", Name: "alpha"}
	b := &corev1.ConfigMap{Namespace: "ns", Name: "beta"}
	kind := corev1.SchemeGroupVersion.WithKind("ConfigMap")

	if subjectFieldManager("team", kind, a) == subjectFieldManager("team", kind, b) {
		t.Fatal("two subjects share one field manager")
	}
	if got := subjectFieldManager("team", kind, a); got != "team/ConfigMap/ns/alpha" {
		t.Fatalf("manager = %q", got)
	}
}

func TestTheFieldManagerOfAGroupedSubjectNamesTheGroupAndTheKind(t *testing.T) {
	subject := &corev1.ConfigMap{Namespace: "ns", Name: "alpha"}
	team := schema.GroupVersionKind{Group: "acme.io", Version: "v1", Kind: "Team"}
	project := schema.GroupVersionKind{Group: "acme.io", Version: "v1", Kind: "Project"}

	if got := subjectFieldManager("team", team, subject); got != "team/acme.io/Team/ns/alpha" {
		t.Fatalf("manager = %q", got)
	}
	if subjectFieldManager("team", team, subject) == subjectFieldManager("team", project, subject) {
		t.Fatal("two kinds with one namespace and name share one field manager")
	}
}

func TestAFieldManagerOfALongSubjectStaysInTheLimitAndStaysDistinct(t *testing.T) {
	long := strings.Repeat("x", 200)
	a := subjectFieldManager("team", schema.GroupVersionKind{}, &corev1.ConfigMap{Namespace: "ns", Name: long + "a"})
	b := subjectFieldManager("team", schema.GroupVersionKind{}, &corev1.ConfigMap{Namespace: "ns", Name: long + "b"})

	if len(a) > maxFieldManagerLength || len(b) > maxFieldManagerLength || a == b {
		t.Fatalf("managers = %q and %q", a, b)
	}
}

type patchRecorder struct {
	patched []string
	version string
}

func recordingClient(live, cached []client.Object) (*reconciler, *patchRecorder) {
	rec := &patchRecorder{}
	cluster := func(objs []client.Object) client.WithWatch {
		return fake.NewClientBuilder().WithScheme(Options{}.Scheme()).WithObjects(objs...).Build()
	}
	cacheClient := interceptor.NewClient(cluster(cached), interceptor.Funcs{
		Patch: func(_ context.Context, _ client.WithWatch, obj client.Object, _ client.Patch, opts ...client.PatchOption) error {
			owner := &client.PatchOptions{}
			owner.ApplyOptions(opts)
			rec.patched = append(rec.patched, owner.FieldManager)
			rec.version = obj.GetResourceVersion()

			return nil
		},
	})

	return &reconciler{client: cacheClient, api: cluster(live), fieldManager: "team"}, rec
}

func TestPatchSendsTheSubjectFieldManagerAndTheResourceVersionOfTheLiveObject(t *testing.T) {
	shared := &corev1.ConfigMap{Namespace: "ns", Name: "directory", ResourceVersion: "7"}
	r, rec := recordingClient([]client.Object{shared.DeepCopy()}, nil)
	subject := &corev1.ConfigMap{Namespace: "ns", Name: "alpha"}

	found, err := r.patchOne(t.Context(), subject, &corev1.ConfigMap{Namespace: "ns", Name: "directory"}, corev1.SchemeGroupVersion.WithKind("ConfigMap"), nil)

	if err != nil || !found {
		t.Fatalf("found = %v, err = %v", found, err)
	}
	if len(rec.patched) != 1 || rec.patched[0] != "team/ConfigMap/ns/alpha" || rec.version == "" {
		t.Fatalf("managers = %v, resourceVersion = %q", rec.patched, rec.version)
	}
}

func TestPatchDoesNotRecreateAnObjectThatTheAPIServerNoLongerHasWhileTheCacheStillDoes(t *testing.T) {
	stale := &corev1.ConfigMap{Namespace: "ns", Name: "directory"}
	r, rec := recordingClient(nil, []client.Object{stale})
	subject := &corev1.ConfigMap{Namespace: "ns", Name: "alpha"}

	found, err := r.patchOne(t.Context(), subject, &corev1.ConfigMap{Namespace: "ns", Name: "directory"}, corev1.SchemeGroupVersion.WithKind("ConfigMap"), nil)

	if err != nil || found || len(rec.patched) != 0 {
		t.Fatalf("found = %v, err = %v, patches = %v", found, err, rec.patched)
	}
}

type deletingReader struct {
	client.Client
	afterRead func(client.Object)
}

func (d deletingReader) Get(ctx context.Context, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
	if err := d.Client.Get(ctx, key, obj, opts...); err != nil {
		return err
	}
	d.afterRead(obj)

	return nil
}

func TestPatchOfAnObjectDeletedAfterTheReadDoesNotRecreateItAndDoesNotFail(t *testing.T) {
	cl, err := client.New(startApplyEnvironment(t), client.Options{Scheme: Options{}.Scheme()})
	if err != nil {
		t.Fatal(err)
	}
	if err := cl.Create(t.Context(), &corev1.ConfigMap{Namespace: "default", Name: "vanishing", Data: map[string]string{"kept": "x"}}); err != nil {
		t.Fatal(err)
	}
	reader := deletingReader{Client: cl, afterRead: func(obj client.Object) {
		if err := cl.Delete(t.Context(), obj); err != nil {
			t.Fatal(err)
		}
	}}
	r := &reconciler{client: cl, api: reader, fieldManager: "team"}
	patch := &corev1.ConfigMap{Namespace: "default", Name: "vanishing", Data: map[string]string{"a": "patched"}}

	found, err := r.patchOne(t.Context(), &corev1.ConfigMap{Namespace: "default", Name: "alpha"}, patch, corev1.SchemeGroupVersion.WithKind("ConfigMap"), nil)

	if found && err == nil {
		t.Fatal("a patch of a deleted object reported success")
	}
	if err != nil && !apierrors.IsConflict(err) {
		t.Fatalf("err = %v, want nil or a conflict that requeues", err)
	}
	if getErr := cl.Get(t.Context(), client.ObjectKeyFromObject(patch), &corev1.ConfigMap{}); !apierrors.IsNotFound(getErr) {
		t.Fatalf("the deleted object came back: %v", getErr)
	}
}

func TestPatchReadsAnUnstructuredObjectThroughItsKind(t *testing.T) {
	live := &corev1.ConfigMap{Namespace: "ns", Name: "directory"}
	r, rec := recordingClient([]client.Object{live}, nil)
	obj := &unstructured.Unstructured{}
	obj.SetGroupVersionKind(corev1.SchemeGroupVersion.WithKind("ConfigMap"))
	obj.SetNamespace("ns")
	obj.SetName("directory")

	found, err := r.patchOne(t.Context(), &corev1.ConfigMap{Namespace: "ns", Name: "alpha"}, obj, obj.GroupVersionKind(), nil)

	if err != nil || !found || len(rec.patched) != 1 {
		t.Fatalf("found = %v, err = %v, patches = %v", found, err, rec.patched)
	}
}

func TestACloneOfTheApplicationKeepsKindsMetricsAndWakesAndOwnsItsServices(t *testing.T) {
	ctx := WithServices(t.Context(), &corev1.Pod{})
	app, _ := scope.Find[*application](ctx)
	app.built = &built{}
	app.subscribeWake()

	clone := WithHTTP(ctx, nil)
	cloned, _ := scope.Find[*application](clone)
	WithServices(clone, &corev1.Secret{})

	if cloned.built != app.built || len(cloned.wakes) != 1 {
		t.Fatalf("kinds kept = %v, wakes = %d", cloned.built == app.built, len(cloned.wakes))
	}
	if len(app.getServices()) != 1 || len(cloned.getServices()) != 2 {
		t.Fatalf("services: original %d, clone %d", len(app.getServices()), len(cloned.getServices()))
	}
}

func TestServicesOfSkipsANilService(t *testing.T) {
	ctx := WithServices(t.Context(), nil, &corev1.Pod{Name: "a"})

	if got := ServicesOf[corev1.Pod](ctx); got.Name != "a" {
		t.Fatalf("pod = %v", got)
	}
}

func TestExplainHandlerWithoutAnApplicationScopeNamesItselfInThePanic(t *testing.T) {
	defer func() {
		if got, _ := recover().(string); !strings.Contains(got, "ExplainHandler") {
			t.Fatalf("panic = %q", got)
		}
	}()
	ExplainHandler(context.Background())
}

func TestExecOutputPastTheLimitIsDropped(t *testing.T) {
	b := &cappedBuffer{limit: 4}

	n, err := b.Write([]byte("abcdef"))
	_, _ = b.Write([]byte("gh"))

	if n != 6 || err != nil || b.String() != "abcd" {
		t.Fatalf("n = %d, err = %v, kept = %q", n, err, b.String())
	}
}

func TestAnExecErrorNamesTheCommandAndNotItsArguments(t *testing.T) {
	if got := commandName([]string{"pg_dump", "--password=hunter2"}); got != "pg_dump" {
		t.Fatalf("name = %q", got)
	}
}

func TestTwoKindsWithTheSameNamespaceAndNamePatchOneObjectWithoutDroppingEachOthersFields(t *testing.T) {
	cl, err := client.New(startApplyEnvironment(t), client.Options{Scheme: Options{}.Scheme()})
	if err != nil {
		t.Fatal(err)
	}
	if err := cl.Create(t.Context(), &corev1.ConfigMap{Namespace: "default", Name: "directory"}); err != nil {
		t.Fatal(err)
	}
	r := &reconciler{client: cl, api: cl, fieldManager: "team"}
	configMapSubject := &corev1.ConfigMap{Namespace: "default", Name: "alpha"}
	secretSubject := &corev1.Secret{Namespace: "default", Name: "alpha"}
	patch := func(subject client.Object, key string) {
		t.Helper()
		obj := &corev1.ConfigMap{Namespace: "default", Name: "directory", Data: map[string]string{key: "x"}}
		if found, err := r.patchOne(t.Context(), subject, obj, corev1.SchemeGroupVersion.WithKind("ConfigMap"), nil); err != nil || !found {
			t.Fatalf("found = %v, err = %v", found, err)
		}
	}

	patch(configMapSubject, "fromConfigMap")
	patch(secretSubject, "fromSecret")

	got := &corev1.ConfigMap{}
	if err := cl.Get(t.Context(), client.ObjectKey{Namespace: "default", Name: "directory"}, got); err != nil {
		t.Fatal(err)
	}
	if got.Data["fromConfigMap"] == "" || got.Data["fromSecret"] == "" {
		t.Fatalf("data = %v, want both keys", got.Data)
	}
}
