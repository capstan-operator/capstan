package operator

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"k8s.io/apimachinery/pkg/version"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/event"
)

type switchableDiscovery struct{ down atomic.Bool }

func (d *switchableDiscovery) ServerVersion() (*version.Info, error) {
	if d.down.Load() {
		return nil, errors.New("connection refused")
	}

	return &version.Info{}, nil
}

func healthRegistry(t *testing.T, disc *switchableDiscovery) (*memberRegistry, chan event.TypedGenericEvent[client.Object]) {
	t.Helper()
	ctx, cancel := context.WithCancel(WithMemberHealthInterval(t.Context(), 10*time.Millisecond))
	t.Cleanup(cancel)
	events := make(chan event.TypedGenericEvent[client.Object], 16)
	registry := newMemberRegistry(nil, nil, "ns", "acme")
	registry.ctx = ctx
	registry.members["eu-1"] = &member{name: "eu-1", discovery: disc}
	registry.subs = []*memberSubscription{{events: events}}
	go registry.watchHealth(ctx)

	return registry, events
}

func TestAProbeThatFindsTheSameStateAsTheLastOneDoesNotResyncTheSubscribers(t *testing.T) {
	_, events := healthRegistry(t, &switchableDiscovery{})

	select {
	case <-events:
		t.Fatal("a resync came with no change of state")
	case <-time.After(200 * time.Millisecond):
	}
}

func TestAMemberThatStopsAnsweringResyncsTheSubscribersOnceAndAgainWhenItAnswersAgain(t *testing.T) {
	disc := &switchableDiscovery{}
	_, events := healthRegistry(t, disc)

	disc.down.Store(true)
	waitForEvent(t, events, "the member going down")
	select {
	case <-events:
		t.Fatal("a second resync came while the member stayed down")
	case <-time.After(200 * time.Millisecond):
	}

	disc.down.Store(false)
	waitForEvent(t, events, "the member coming back")
}

func waitForEvent(t *testing.T, events chan event.TypedGenericEvent[client.Object], what string) {
	t.Helper()
	select {
	case <-events:
	case <-time.After(5 * time.Second):
		t.Fatalf("no resync after %s", what)
	}
}

func TestAMemberThatFlapsBackUpWhileACatchUpRunsGetsOneCatchUpNotTwo(t *testing.T) {
	var calls atomic.Int32
	release := make(chan struct{})
	done := make(chan struct{})
	catching := &catchUps{}
	run := func() {
		calls.Add(1)
		<-release
		close(done)
	}

	catching.start("eu-1", run)
	catching.start("eu-1", run)
	close(release)
	<-done

	if got := calls.Load(); got != 1 {
		t.Fatalf("catch-ups = %d, want 1", got)
	}
}
