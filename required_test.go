package operator

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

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
	return Options{Name: "lights", Requires: kinds}
}

func TestStartupFailsWhenARequiredKindIsNotServed(t *testing.T) {
	cfg := clusterServing(t, "Beacon")

	err := checkRequiredServed(cfg, requiring(KindOf(lightGroup, &Lantern{})))

	if err == nil || !strings.Contains(err.Error(), "light.example.com/v1 Lantern is not served by the cluster; install it first") {
		t.Fatalf("err = %v", err)
	}
}

func TestStartupFailsWhenTheGroupOfARequiredKindIsNotServed(t *testing.T) {
	cfg := clusterServing(t)
	opts := requiring(KindOf(schema.GroupVersion{Group: "other.example.com", Version: "v1"}, &Lantern{}))

	err := checkRequiredServed(cfg, opts)

	if err == nil || !strings.Contains(err.Error(), "other.example.com/v1 Lantern is not served by the cluster") {
		t.Fatalf("err = %v", err)
	}
}

func TestStartupPassesWhenEveryRequiredKindIsServed(t *testing.T) {
	cfg := clusterServing(t, "Lantern", "Beacon")

	err := checkRequiredServed(cfg, requiring(KindOf(lightGroup, &Lantern{}), KindOf(lightGroup, &Beacon{})))

	if err != nil {
		t.Fatal(err)
	}
}

func TestStartupAsksNothingOfAClusterWhenNothingIsRequired(t *testing.T) {
	if err := checkRequiredServed(&rest.Config{Host: "http://127.0.0.1:1"}, Options{}); err != nil {
		t.Fatal(err)
	}
}
