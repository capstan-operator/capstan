package operator

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/rest"
)

var lightGroup = schema.GroupVersion{Group: "light.example.com", Version: "v1"}

func clusterServing(t *testing.T, served ...string) *rest.Config {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/apis/"+lightGroup.String() {
			http.NotFound(w, r)
			return
		}
		list := metav1.APIResourceList{GroupVersion: lightGroup.String()}
		for _, kind := range served {
			list.APIResources = append(list.APIResources, metav1.APIResource{Name: strings.ToLower(kind) + "s", Kind: kind})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(list)
	}))
	t.Cleanup(srv.Close)

	return &rest.Config{Host: srv.URL}
}

func requiring(kinds ...Kind) Options {
	return Options{Name: "lights", Requires: kinds, Controllers: func(c *Router, _ *Config) {
		c.Reconcile(func(*Request, *corev1.ConfigMap) *Result { return nil }).Owns[Lantern]().Owns[Beacon]()
	}}
}

func requiringInMembers(kinds ...Kind) Options {
	return Options{Name: "lights", Requires: kinds, Controllers: func(c *Router, _ *Config) {
		c.Reconcile(func(*Request, *corev1.ConfigMap) *Result { return nil }).Members().OwnsInMembers[Lantern]().ReadsInMembers[Beacon]()
	}}
}

func TestStartupFailsWhenARequiredKindIsNotServed(t *testing.T) {
	cfg := clusterServing(t, "Beacon")

	err := checkRequiredServed(t.Context(), cfg, requiring(KindOf(lightGroup, &Lantern{})))

	if err == nil || !strings.Contains(err.Error(), "light.example.com/v1 Lantern is not served by the cluster; install it first") {
		t.Fatalf("err = %v", err)
	}
}

func TestStartupFailsWhenTheGroupOfARequiredKindIsNotServed(t *testing.T) {
	cfg := clusterServing(t)
	opts := requiring(KindOf(schema.GroupVersion{Group: "other.example.com", Version: "v1"}, &Lantern{}))

	err := checkRequiredServed(t.Context(), cfg, opts)

	if err == nil || !strings.Contains(err.Error(), "other.example.com/v1 Lantern is not served by the cluster") {
		t.Fatalf("err = %v", err)
	}
}

func TestStartupPassesWhenEveryRequiredKindIsServed(t *testing.T) {
	cfg := clusterServing(t, "Lantern", "Beacon")

	err := checkRequiredServed(t.Context(), cfg, requiring(KindOf(lightGroup, &Lantern{}), KindOf(lightGroup, &Beacon{})))

	if err != nil {
		t.Fatal(err)
	}
}

func TestStartupAsksNothingOfAClusterWhenNothingIsRequired(t *testing.T) {
	if err := checkRequiredServed(t.Context(), &rest.Config{Host: "http://127.0.0.1:1"}, Options{}); err != nil {
		t.Fatal(err)
	}
}

func TestStartupDoesNotAskTheHubForARequiredKindThatOnlyMembersUse(t *testing.T) {
	cfg := clusterServing(t)

	err := checkRequiredServed(t.Context(), cfg, requiringInMembers(KindOf(lightGroup, &Lantern{}), KindOf(lightGroup, &Beacon{})))

	if err != nil {
		t.Fatal(err)
	}
}

func TestStartupStopsAskingTheClusterWhenTheContextEnds(t *testing.T) {
	hang := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-hang }))
	t.Cleanup(func() { close(hang); srv.Close() })
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()

	start := time.Now()
	err := checkRequiredServed(ctx, &rest.Config{Host: srv.URL}, requiring(KindOf(lightGroup, &Lantern{})))

	if err == nil || time.Since(start) > 5*time.Second {
		t.Fatalf("err = %v after %v", err, time.Since(start))
	}
}
