package operator

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"sync"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/selection"
	"k8s.io/apimachinery/pkg/util/wait"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/apiutil"
)

const (
	memberHealthInterval = 30 * time.Second
	memberCatchUpPoll    = 50 * time.Millisecond
)

type memberHealthKey struct{}

// WithMemberHealthInterval returns ctx for a test run that probes the members every d instead of every 30 seconds.
func WithMemberHealthInterval(ctx context.Context, d time.Duration) context.Context {
	return context.WithValue(ctx, memberHealthKey{}, d)
}

func (r *memberRegistry) healthInterval() time.Duration {
	if d, ok := r.ctx.Value(memberHealthKey{}).(time.Duration); ok && d > 0 {
		return d
	}

	return memberHealthInterval
}

func (r *memberRegistry) watchHealth(ctx context.Context) {
	ticker := time.NewTicker(r.healthInterval())
	defer ticker.Stop()
	up := map[*member]bool{}
	catching := &catchUps{}
	for {
		select {
		case <-ticker.C:
			wentDown, recovered := r.probeAll(ctx, up)
			if wentDown {
				r.resyncAll()
			}
			for _, m := range recovered {
				catching.start(m, func() { r.catchUp(m) })
			}
		case <-ctx.Done():
			return
		}
	}
}

func (r *memberRegistry) probeAll(ctx context.Context, up map[*member]bool) (bool, []*member) {
	r.mu.RLock()
	connected := map[string]*member{}
	live := map[*member]bool{}
	for name, m := range r.members {
		if m.err == nil {
			connected[name] = m
			live[m] = true
		}
	}
	r.mu.RUnlock()

	for m := range up {
		if !live[m] {
			delete(up, m)
		}
	}

	var wg sync.WaitGroup
	var mu sync.Mutex
	reachable := map[string]bool{}
	for name, m := range connected {
		wg.Go(func() {
			ok := m.answers(ctx) == nil
			mu.Lock()
			reachable[name] = ok
			mu.Unlock()
		})
	}
	wg.Wait()

	wentDown := false
	var recovered []*member
	for name, ok := range reachable {
		m := connected[name]
		was, known := up[m]
		if !known {
			was = true
		}
		up[m] = ok
		if was != ok {
			m.catching.Store(true)
			if ok {
				recovered = append(recovered, m)
			} else {
				wentDown = true
			}
			slog.InfoContext(ctx, "member reachability changed", "member", name, "reachable", ok)
		}
	}

	if ctx.Err() != nil {
		return false, nil
	}

	return wentDown, recovered
}

type catchUps struct {
	mu      sync.Mutex
	running map[*member]bool
}

func (c *catchUps) start(m *member, run func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.running[m] {
		return
	}
	if c.running == nil {
		c.running = map[*member]bool{}
	}
	c.running[m] = true
	go func() {
		defer func() {
			c.mu.Lock()
			delete(c.running, m)
			c.mu.Unlock()
		}()
		run()
	}()
}

func (r *memberRegistry) catchUp(m *member) {
	ctx := cmp.Or(m.ctx, r.ctx)
	waitCtx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	var wg sync.WaitGroup
	for _, p := range r.plans() {
		wg.Go(func() {
			err := wait.PollUntilContextCancel(waitCtx, memberCatchUpPoll, true, func(ctx context.Context) (bool, error) {
				return r.cachesAgree(ctx, m, p), nil
			})
			if err != nil && ctx.Err() == nil {
				slog.WarnContext(ctx, "a member cache did not catch up with its API server, resyncing anyway", "member", m.name, "kind", p.typ)
			}
		})
	}
	wg.Wait()
	if ctx.Err() == nil {
		m.catching.Store(false)
		r.resyncAll()
	}
}

func (r *memberRegistry) cachesAgree(ctx context.Context, m *member, p *memberPlan) bool {
	gvk, err := apiutil.GVKForObject(p.new(), r.scheme)
	if err != nil {
		return true
	}
	mapping, err := m.cluster.GetRESTMapper().RESTMapping(gvk.GroupKind(), gvk.Version)
	if err != nil {
		return meta.IsNoMatchError(err)
	}
	opts := []client.ListOption{}
	if p.filtered() {
		opts = append(opts, client.MatchingLabelsSelector{Selector: labels.NewSelector().Add(mustRequirement(r.keys.uid, selection.Exists))})
	}
	namespaces := []string{""}
	if mapping.Scope.Name() == meta.RESTScopeNameNamespace && len(r.watch) > 0 {
		namespaces = r.watch
	}
	for _, ns := range namespaces {
		scoped := opts
		if ns != "" {
			scoped = append(slices.Clone(opts), client.InNamespace(ns))
		}
		live, err := r.versionsIn(ctx, m.cluster.GetAPIReader(), gvk, p, scoped)
		if apierrors.IsForbidden(err) || meta.IsNoMatchError(err) {
			continue
		}
		if err != nil {
			return false
		}
		cached, err := r.versionsIn(ctx, m.cluster.GetCache(), gvk, p, scoped)
		if err != nil || !maps.Equal(live, cached) {
			return false
		}
	}

	return true
}

func (r *memberRegistry) versionsIn(ctx context.Context, reader client.Reader, gvk schema.GroupVersionKind, p *memberPlan, opts []client.ListOption) (map[string]string, error) {
	var list client.ObjectList
	if _, ok := p.new().(*unstructured.Unstructured); ok {
		u := &unstructured.UnstructuredList{}
		u.SetGroupVersionKind(gvk.GroupVersion().WithKind(gvk.Kind + "List"))
		list = u
	} else {
		typed, err := r.scheme.New(gvk.GroupVersion().WithKind(gvk.Kind + "List"))
		if err != nil {
			return nil, err
		}
		list = typed.(client.ObjectList)
	}
	if err := reader.List(ctx, list, opts...); err != nil {
		return nil, err
	}
	items, err := meta.ExtractList(list)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, item := range items {
		o, err := meta.Accessor(item)
		if err != nil {
			return nil, err
		}
		out[fmt.Sprintf("%s/%s", o.GetNamespace(), o.GetName())] = o.GetResourceVersion()
	}

	return out, nil
}
