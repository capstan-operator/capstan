package operator

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

const memberHealthInterval = 30 * time.Second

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
	up := map[string]bool{}
	for {
		select {
		case <-ticker.C:
			if r.probeAll(ctx, up) {
				r.resyncAll()
			}
		case <-ctx.Done():
			return
		}
	}
}

func (r *memberRegistry) probeAll(ctx context.Context, up map[string]bool) bool {
	r.mu.RLock()
	connected := map[string]*member{}
	for name, m := range r.members {
		if m.err == nil {
			connected[name] = m
		}
	}
	r.mu.RUnlock()

	for name := range up {
		if connected[name] == nil {
			delete(up, name)
		}
	}

	var wg sync.WaitGroup
	var mu sync.Mutex
	reachable := map[string]bool{}
	for name, m := range connected {
		wg.Go(func() {
			ok := m.reachable(ctx) == nil
			mu.Lock()
			reachable[name] = ok
			mu.Unlock()
		})
	}
	wg.Wait()

	flipped := false
	for name, ok := range reachable {
		was, known := up[name]
		if !known {
			was = true
		}
		up[name] = ok
		if was != ok {
			flipped = true
			slog.InfoContext(ctx, "member reachability changed", "member", name, "reachable", ok)
		}
	}

	return flipped && ctx.Err() == nil
}
