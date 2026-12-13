package operator

import (
	"strings"
	"testing"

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
