package operator

import (
	"context"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/rest"
)

func TestInAClusterTheLeaderIsElectedAndThePortsAreFixed(t *testing.T) {
	m := managerOptions(t.Context(), Options{Name: "caches"})

	health := servedPorts(t.Context()).health
	if !m.LeaderElection || m.LeaderElectionID != "caches" || m.Metrics.BindAddress != ":8080" || health != 8081 {
		t.Fatalf("leader=%v id=%q metrics=%q health=%d", m.LeaderElection, m.LeaderElectionID, m.Metrics.BindAddress, health)
	}
}

func TestALocalRunHasNoLeaderElectionAndTakesFreePorts(t *testing.T) {
	m := managerOptions(Local(t.Context()), Options{Name: "caches"})

	health := servedPorts(Local(t.Context())).health
	if m.LeaderElection || m.Metrics.BindAddress != "0" || health != 0 {
		t.Fatalf("leader=%v metrics=%q health=%d", m.LeaderElection, m.Metrics.BindAddress, health)
	}
}

func TestServeNeedsANameForTheLeaderLockOutsideALocalRun(t *testing.T) {
	err := Serve(t.Context(), Options{}, &rest.Config{})

	if err == nil || !strings.Contains(err.Error(), "Options.Name") {
		t.Fatalf("err = %v", err)
	}
}

func TestServeBuildsTheControllersOnce(t *testing.T) {
	calls := 0
	opts := Options{Name: "caches", Controllers: func(c *Router, _ *Config) {
		calls++
		c.Reconcile(func(*Request, *corev1.ConfigMap) *Result { return nil })
	}}
	ctx, cancel := context.WithCancel(Local(t.Context()))
	cancel()

	_ = Serve(ctx, opts, &rest.Config{Host: "http://127.0.0.1:1"})

	if calls != 1 {
		t.Fatalf("Controllers ran %d times, want 1", calls)
	}
}

func TestTwoBootsOfOneOptionsDoNotShareTheirRouterOrBindings(t *testing.T) {
	calls := 0
	opts := Options{Name: "caches", Controllers: func(c *Router, _ *Config) {
		calls++
		c.Reconcile(func(*Request, *corev1.ConfigMap) *Result { return nil })
	}}
	_, firstOpts, err := bootOptions(NewContext(t.Context()), opts)
	if err != nil {
		t.Fatal(err)
	}
	_, secondOpts, err := bootOptions(NewContext(t.Context()), firstOpts)
	if err != nil {
		t.Fatal(err)
	}

	one, two := routerOf(firstOpts), routerOf(secondOpts)

	if one == two || (*one.bindings)[0] == (*two.bindings)[0] || firstOpts.mustKinds().scheme == secondOpts.mustKinds().scheme || calls != 2 {
		t.Fatalf("routers shared = %v, bindings shared = %v, scheme shared = %v, Controllers ran %d times, want 2", one == two, (*one.bindings)[0] == (*two.bindings)[0], firstOpts.mustKinds().scheme == secondOpts.mustKinds().scheme, calls)
	}
}
