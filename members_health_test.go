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

	m1 := &member{name: "eu-1"}
	catching.start(m1, run)
	catching.start(m1, run)
	close(release)
	<-done

	if got := calls.Load(); got != 1 {
		t.Fatalf("catch-ups = %d, want 1", got)
	}
}

func TestACatchUpOfAReplacedMemberConnectionStartsWhileTheOldOneStillRuns(t *testing.T) {
	release := make(chan struct{})
	ran := make(chan struct{})
	catching := &catchUps{}
	old := &member{name: "eu-1"}
	fresh := &member{name: "eu-1"}
	fresh.catching.Store(true)

	catching.start(old, func() { <-release })
	catching.start(fresh, func() {
		fresh.catching.Store(false)
		close(ran)
	})

	select {
	case <-ran:
	case <-time.After(5 * time.Second):
		t.Fatal("the catch-up of the new connection did not run")
	}
	close(release)
	if fresh.catching.Load() {
		t.Fatal("the new connection is still catching up")
	}
}

func TestAHealthyReplacementOfADownMemberStartsNoCatchUp(t *testing.T) {
	registry := newMemberRegistry(nil, nil, "ns", "acme")
	disc := &switchableDiscovery{}
	old := &member{name: "eu-1", discovery: disc}
	registry.members["eu-1"] = old
	up := map[*member]bool{}
	disc.down.Store(true)
	registry.probeAll(t.Context(), up)

	fresh := &member{name: "eu-1", discovery: &switchableDiscovery{}}
	registry.members["eu-1"] = fresh
	wentDown, recovered := registry.probeAll(t.Context(), up)

	if wentDown || len(recovered) != 0 || fresh.catching.Load() {
		t.Fatalf("wentDown = %v, recovered = %d, catching = %v", wentDown, len(recovered), fresh.catching.Load())
	}
	if len(up) != 1 {
		t.Fatalf("tracked connections = %d, want 1", len(up))
	}
}

func TestAReplacementThatIsDownAtOnceCountsAsAFlip(t *testing.T) {
	registry := newMemberRegistry(nil, nil, "ns", "acme")
	downOld := &switchableDiscovery{}
	downOld.down.Store(true)
	registry.members["eu-1"] = &member{name: "eu-1", discovery: downOld}
	up := map[*member]bool{}
	registry.probeAll(t.Context(), up)

	down := &switchableDiscovery{}
	down.down.Store(true)
	registry.members["eu-1"] = &member{name: "eu-1", discovery: down}
	wentDown, _ := registry.probeAll(t.Context(), up)

	if !wentDown {
		t.Fatal("a replacement that is down was not seen as a flip")
	}
}
