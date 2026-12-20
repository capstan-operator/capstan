package operator

import (
	"context"
	"errors"
	"fmt"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

type getKindFunc func(ctx context.Context, gvk schema.GroupVersionKind, name, namespace string) (*unstructured.Unstructured, error)

type listKindFunc func(ctx context.Context, gvk schema.GroupVersionKind, selector map[string]string, namespace string) ([]unstructured.Unstructured, error)

// GetKind returns the object of a kind that has no Go type, or nil when absent.
// A namespaced subject reads from its own namespace. The controller or the webhook must declare the kind with ReadsKind, WatchesKind or ReadsAllKinds.
func (r *Request) GetKind(gvk schema.GroupVersionKind, name string, opts ...ReadOption) (*unstructured.Unstructured, error) {
	if r.getKind == nil {
		return nil, errors.New("GetKind has no reader, run the request in a cluster or give it objects with Reading")
	}
	if err := refuseAllNamespaces("GetKind", opts); err != nil {
		return nil, err
	}
	namespace := r.namespaceOf(opts)
	obj, err := r.getKind(r.ctx, gvk, name, namespace)
	r.trace.gotKind(gvk, namespace, name, err == nil && obj != nil, err)
	if err != nil || obj == nil {
		return nil, err
	}
	r.redactor.noteObjects(obj)

	return obj, nil
}

// ListKind returns the objects of a kind that has no Go type and carry every label of selector. A nil selector matches every object.
// A namespaced subject sees its own namespace, a cluster-scoped subject sees all, and InAllNamespaces gives all to either.
// The controller or the webhook must declare the kind with ReadsKind, WatchesKind or ReadsAllKinds.
func (r *Request) ListKind(gvk schema.GroupVersionKind, selector map[string]string, opts ...ReadOption) ([]unstructured.Unstructured, error) {
	if r.listKind == nil {
		return nil, errors.New("ListKind has no reader, run the request in a cluster or give it objects with Reading")
	}
	namespace := r.namespaceOf(opts)
	items, err := r.listKind(r.ctx, gvk, selector, namespace)
	r.trace.listedKind(gvk, namespace, len(items), err)
	if err != nil {
		return nil, err
	}
	for i := range items {
		r.redactor.noteObjects(&items[i])
	}

	return items, nil
}

func (r *Request) readKindsFrom(objs []client.Object) {
	var kinds []*unstructured.Unstructured
	for _, o := range objs {
		if u, ok := o.(*unstructured.Unstructured); ok {
			kinds = append(kinds, u)
		}
	}
	r.getKind = func(_ context.Context, gvk schema.GroupVersionKind, name, namespace string) (*unstructured.Unstructured, error) {
		for _, u := range kinds {
			if u.GroupVersionKind() == gvk && u.GetName() == name && visibleFrom(namespace, u) {
				return u, nil
			}
		}

		return nil, nil
	}
	r.listKind = func(_ context.Context, gvk schema.GroupVersionKind, selector map[string]string, namespace string) ([]unstructured.Unstructured, error) {
		var out []unstructured.Unstructured
		for _, u := range kinds {
			if u.GroupVersionKind() == gvk && labels.SelectorFromSet(selector).Matches(labels.Set(u.GetLabels())) && visibleFrom(namespace, u) {
				out = append(out, *u)
			}
		}

		return out, nil
	}
}

type kindSource struct {
	reader     client.Reader
	namespaced bool
	watched    bool
}

func (r *reconciler) kindSource(gvk schema.GroupVersionKind) (kindSource, error) {
	declared, cached := r.binding.kindRead(gvk)
	if !cached && !r.binding.allKinds {
		if r.webhook {
			return kindSource{}, fmt.Errorf("kind %s is not declared on the webhook, add ReadsKind or ReadsAllKinds", gvk)
		}

		return kindSource{}, fmt.Errorf("kind %s is not declared on the controller, add ReadsKind, WatchesKind or ReadsAllKinds", gvk)
	}
	if r.mapper == nil {
		return kindSource{}, errors.New("reading kinds needs a cluster connection")
	}
	mapping, err := r.mapper.RESTMapping(gvk.GroupKind(), gvk.Version)
	if err != nil {
		if meta.IsNoMatchError(err) {
			return kindSource{}, fmt.Errorf("kind %s is unknown to the cluster: no resource serves it", gvk)
		}

		return kindSource{}, fmt.Errorf("resolve kind %s: %w", gvk, err)
	}
	source := kindSource{reader: r.api, namespaced: mapping.Scope.Name() == meta.RESTScopeNameNamespace, watched: declared.watch}
	if cached {
		source.reader = r.cache
	}

	return source, nil
}

func (r *reconciler) kindGetter(reads *readRun) getKindFunc {
	return func(ctx context.Context, gvk schema.GroupVersionKind, name, namespace string) (*unstructured.Unstructured, error) {
		source, err := r.kindSource(gvk)
		if err != nil {
			return nil, err
		}
		key := client.ObjectKey{Name: name}
		if source.namespaced {
			key.Namespace = namespace
		}
		if source.watched {
			reads.getKind(gvk, key.Namespace, name)
		}
		obj := &unstructured.Unstructured{}
		obj.SetGroupVersionKind(gvk)
		ctx, end := startKindSpan(ctx, "get", gvk.Kind, key.Namespace, name)
		err = source.reader.Get(ctx, key, obj)
		if r.webhook && r.api != nil && apierrors.IsNotFound(err) {
			err = r.api.Get(ctx, key, obj)
		}
		end(client.IgnoreNotFound(err))
		if err != nil {
			if apierrors.IsNotFound(err) {
				return nil, nil
			}

			return nil, fmt.Errorf("get %s %s: %w", gvk, name, err)
		}

		return obj, nil
	}
}

func (r *reconciler) kindLister(reads *readRun) listKindFunc {
	return func(ctx context.Context, gvk schema.GroupVersionKind, selector map[string]string, namespace string) ([]unstructured.Unstructured, error) {
		source, err := r.kindSource(gvk)
		if err != nil {
			return nil, err
		}
		opts := []client.ListOption{client.MatchingLabels(selector)}
		if source.namespaced && namespace != "" {
			opts = append(opts, client.InNamespace(namespace))
		}
		if source.watched {
			reads.listKind(gvk, namespace)
		}
		list := &unstructured.UnstructuredList{}
		list.SetGroupVersionKind(gvk.GroupVersion().WithKind(gvk.Kind + "List"))
		ctx, end := startKindSpan(ctx, "list", gvk.Kind, namespace, "")
		err = source.reader.List(ctx, list, opts...)
		end(err)
		if err != nil {
			return nil, fmt.Errorf("list %s: %w", gvk, err)
		}

		return list.Items, nil
	}
}
