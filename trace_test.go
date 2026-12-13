package operator

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestOnlyTheLastFiveTracesOfASubjectAreKept(t *testing.T) {
	store := newTraceStore(10)
	key := subjectKey{"g", "Lantern", "ns", "porch"}

	for i := range 8 {
		store.add(key, Trace{Generation: int64(i)})
	}

	got, _ := store.get(key)
	if len(got.Traces) != 5 || got.Traces[0].Generation != 7 || got.Traces[4].Generation != 3 {
		t.Fatalf("traces = %+v", got.Traces)
	}
}

func TestTheSubjectsUsedLeastRecentlyLeaveFirst(t *testing.T) {
	store := newTraceStore(3)
	key := func(i int) subjectKey { return subjectKey{"g", "Lantern", "ns", fmt.Sprint("n", i)} }
	for i := range 3 {
		store.add(key(i), Trace{})
	}

	store.add(key(0), Trace{})
	store.add(key(3), Trace{})

	if _, kept := store.get(key(1)); kept {
		t.Fatal("the subject used least recently stayed")
	}
	for _, i := range []int{0, 2, 3} {
		if _, kept := store.get(key(i)); !kept {
			t.Errorf("subject %d left", i)
		}
	}
}

func TestADeletedSubjectLeavesTheStore(t *testing.T) {
	store := newTraceStore(3)
	key := subjectKey{"g", "Lantern", "ns", "porch"}
	store.add(key, Trace{})

	store.forget(key)

	if _, kept := store.get(key); kept || len(store.subjectsOf("", "")) != 0 {
		t.Fatal("the subject stayed")
	}
}

func TestFailuresCountUntilASuccess(t *testing.T) {
	store := newTraceStore(3)
	key := subjectKey{"g", "Lantern", "ns", "porch"}

	store.add(key, Trace{Error: "a"})
	store.add(key, Trace{Error: "b"})
	twice := store.failures(key)
	store.add(key, Trace{})

	if twice != 2 || store.failures(key) != 0 {
		t.Fatalf("twice=%d now=%d", twice, store.failures(key))
	}
}

func TestTheListGivesTheLastReadyOfEachSubjectOfTheKind(t *testing.T) {
	store := newTraceStore(5)
	store.add(subjectKey{"g", "Lantern", "ns", "b"}, Trace{Ready: &TraceReady{Status: "False", Reason: "Progressing"}})
	store.add(subjectKey{"g", "Lantern", "ns", "a"}, Trace{Ready: &TraceReady{Status: "True", Reason: "Ready"}})
	store.add(subjectKey{"g", "Beacon", "ns", "c"}, Trace{})

	got := store.subjectsOf("lantern", "")

	if len(got) != 2 || got[0].Name != "a" || got[0].ReadyReason != "Ready" || got[1].ReadyStatus != "False" {
		t.Fatalf("got %+v", got)
	}
}

func TestScrubCleansEveryTextOfATrace(t *testing.T) {
	trace := Trace{
		Error:   "token s3cret failed",
		Reads:   []TraceRead{{Error: "s3cret"}},
		Applied: []TraceObject{{Message: "s3cret", Error: "s3cret"}},
		Members: []TraceMember{{Message: "s3cret"}},
		Ready:   &TraceReady{Message: "s3cret", Computed: &TraceReady{Message: "s3cret"}},
	}

	scrub(&trace, func(s string) string { return strings.ReplaceAll(s, "s3cret", redacted) })

	if got, _ := json.Marshal(trace); strings.Contains(string(got), "s3cret") {
		t.Fatalf("a secret stayed: %s", got)
	}
}
