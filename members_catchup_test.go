package operator

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/cluster"
	"sigs.k8s.io/controller-runtime/pkg/event"
)

type listOnly struct {
	cache.Cache
	list func(ctx context.Context, list client.ObjectList, opts ...client.ListOption) error
}

func (l listOnly) List(ctx context.Context, list client.ObjectList, opts ...client.ListOption) error {
	return l.list(ctx, list, opts...)
}

type fakeMemberCluster struct {
	cluster.Cluster
	api, cached listOnly
	mapper      meta.RESTMapper
}

func (c fakeMemberCluster) GetAPIReader() client.Reader    { return c.api }
func (c fakeMemberCluster) GetCache() cache.Cache          { return c.cached }
func (c fakeMemberCluster) GetRESTMapper() meta.RESTMapper { return c.mapper }

func catchUpRegistry(t *testing.T, kinds ...client.Object) *memberRegistry {
	t.Helper()
	registry := newMemberRegistry(nil, scheme.Scheme, "ns", "acme")
	registry.ctx = t.Context()
	registry.timeout = 2 * time.Second
	var memberKinds []memberKind
	for _, k := range kinds {
		memberKinds = append(memberKinds, memberKind{typ: "kind", new: func() client.Object { return k.DeepCopyObject().(client.Object) }})
	}
	if _, err := registry.subscribe("acme.test", "Cache", memberKinds, nil, newReadTracker()); err != nil {
		t.Fatal(err)
	}

	return registry
}

func mapperFor(t *testing.T) meta.RESTMapper {
	t.Helper()
	m := meta.NewDefaultRESTMapper(nil)
	m.Add(corev1.SchemeGroupVersion.WithKind("Secret"), meta.RESTScopeNamespace)
	m.Add(corev1.SchemeGroupVersion.WithKind("ConfigMap"), meta.RESTScopeNamespace)

	return m
}

func readerOf(t *testing.T, objs ...runtime.Object) listOnly {
	t.Helper()
	c := fake.NewClientBuilder().WithScheme(scheme.Scheme).WithRuntimeObjects(objs...).Build()

	return listOnly{list: func(ctx context.Context, list client.ObjectList, opts ...client.ListOption) error {
		return c.List(ctx, list, opts...)
	}}
}

func forbiddenFor(inner listOnly, resource string) listOnly {
	return listOnly{list: func(ctx context.Context, list client.ObjectList, opts ...client.ListOption) error {
		if _, ok := list.(*corev1.SecretList); ok {
			return apierrors.NewForbidden(schema.GroupResource{Resource: resource}, "", nil)
		}

		return inner.list(ctx, list, opts...)
	}}
}

func TestAKindTheMemberForbidsDoesNotDelayTheCatchUpOfTheOtherKinds(t *testing.T) {
	registry := catchUpRegistry(t, &corev1.Secret{}, &corev1.ConfigMap{})
	data := readerOf(t, settings())
	m := &member{name: "eu-1", cluster: fakeMemberCluster{api: forbiddenFor(data, "secrets"), cached: data, mapper: mapperFor(t)}}
	m.catching.Store(true)

	started := time.Now()
	registry.catchUp(m)

	if m.catching.Load() || time.Since(started) > time.Second {
		t.Fatalf("catching = %v after %s", m.catching.Load(), time.Since(started))
	}
}

func TestACatchUpStopsWhenItsMemberIsReplaced(t *testing.T) {
	registry := catchUpRegistry(t, &corev1.ConfigMap{})
	registry.timeout = time.Minute
	api := readerOf(t, settings())
	m := &member{name: "eu-1", cluster: fakeMemberCluster{api: api, cached: readerOf(t), mapper: mapperFor(t)}}
	m.ctx, m.cancel = context.WithCancel(t.Context())
	m.catching.Store(true)
	done := make(chan struct{})
	go func() { registry.catchUp(m); close(done) }()

	m.stop()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("the catch-up kept polling a stopped member")
	}
}

func TestNoReadReachesAMemberWhoseCacheIsStillCatchingUpAfterItCameBack(t *testing.T) {
	disc := &switchableDiscovery{}
	var cacheCurrent atomic.Bool
	api := readerOf(t, settings())
	current := readerOf(t, settings())
	stale := readerOf(t)
	cached := listOnly{list: func(ctx context.Context, list client.ObjectList, opts ...client.ListOption) error {
		if cacheCurrent.Load() {
			return current.list(ctx, list, opts...)
		}

		return stale.list(ctx, list, opts...)
	}}
	ctx, cancel := context.WithCancel(WithMemberHealthInterval(t.Context(), 10*time.Millisecond))
	t.Cleanup(cancel)
	registry := catchUpRegistry(t, &corev1.ConfigMap{})
	registry.ctx = ctx
	registry.timeout = time.Minute
	events := registry.subs[0].events
	m := &member{name: "eu-1", discovery: disc, cluster: fakeMemberCluster{api: api, cached: cached, mapper: mapperFor(t)}}
	registry.members["eu-1"] = m
	go registry.watchHealth(ctx)

	disc.down.Store(true)
	drain(t, events)
	disc.down.Store(false)
	time.Sleep(300 * time.Millisecond)

	if _, err := registry.resolve(ctx, "eu-1"); err == nil {
		t.Fatal("a read reached the member before its cache agreed")
	}
	select {
	case <-events:
		t.Fatal("a resync came before the cache agreed")
	default:
	}

	cacheCurrent.Store(true)
	drain(t, events)
	if _, err := registry.resolve(ctx, "eu-1"); err != nil {
		t.Fatalf("resolve after the catch-up: %v", err)
	}
}

func drain(t *testing.T, events chan event.TypedGenericEvent[client.Object]) {
	t.Helper()
	waitForEvent(t, events, "the member state change")
}

func settings() *corev1.ConfigMap {
	return &corev1.ConfigMap{Name: "settings", Namespace: "ns", Labels: map[string]string{"acme/subject-uid": "u1"}}
}

func inNamespace(opts []client.ListOption) string {
	o := &client.ListOptions{}
	o.ApplyOptions(opts)

	return o.Namespace
}

func TestAForbiddenNamespaceDoesNotHideAStaleCacheInTheNextOne(t *testing.T) {
	registry := catchUpRegistry(t, &corev1.ConfigMap{})
	registry.watch = []string{"first", "ns"}
	live := readerOf(t, settings())
	api := listOnly{list: func(ctx context.Context, list client.ObjectList, opts ...client.ListOption) error {
		if inNamespace(opts) == "first" {
			return apierrors.NewForbidden(schema.GroupResource{Resource: "configmaps"}, "", nil)
		}

		return live.list(ctx, list, opts...)
	}}
	m := &member{name: "eu-1", cluster: fakeMemberCluster{api: api, cached: readerOf(t), mapper: mapperFor(t)}}

	if registry.cachesAgree(t.Context(), m, registry.plans()[0]) {
		t.Fatal("the caches agreed while the second namespace was stale")
	}
}

func TestAMappingErrorOtherThanNoMatchIsNotACaughtUpCache(t *testing.T) {
	registry := catchUpRegistry(t, &corev1.ConfigMap{})
	data := readerOf(t, settings())
	m := &member{name: "eu-1", cluster: fakeMemberCluster{api: data, cached: data, mapper: failingMapper{}}}

	if registry.cachesAgree(t.Context(), m, registry.plans()[0]) {
		t.Fatal("the caches agreed on a mapping error")
	}
}

type failingMapper struct{ meta.RESTMapper }

func (failingMapper) RESTMapping(schema.GroupKind, ...string) (*meta.RESTMapping, error) {
	return nil, errors.New("discovery unreachable")
}
