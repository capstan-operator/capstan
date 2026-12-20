package operator

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
	"sigs.k8s.io/controller-runtime/pkg/manager"
)

func readyzStatus(t *testing.T, h *healthServer) int {
	t.Helper()
	rec := httptest.NewRecorder()
	h.handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))

	return rec.Code
}

func TestReadyzFailsWhileTheWebhookCertificateIsNotLoaded(t *testing.T) {
	store, err := newCertStore()
	if err != nil {
		t.Fatal(err)
	}
	h := &healthServer{part: servesProbes, ready: map[string]healthz.Checker{"webhook-certificates": store.Ready}}

	before := readyzStatus(t, h)
	if _, err := store.load(certSecret(t)); err != nil {
		t.Fatal(err)
	}
	after := readyzStatus(t, h)

	if before != http.StatusInternalServerError || after != http.StatusOK {
		t.Fatalf("before=%d after=%d", before, after)
	}
}

func TestHealthzIgnoresTheReadinessChecks(t *testing.T) {
	failing := map[string]healthz.Checker{"never": func(*http.Request) error { return errors.New("no") }}
	h := &healthServer{part: servesProbes, ready: failing}
	rec := httptest.NewRecorder()

	h.handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
}

func TestAConversionBodyOverTheCapIsRefused(t *testing.T) {
	body := `{"request":{"uid":"x","desiredAPIVersion":"v1","objects":[{"pad":"` + strings.Repeat("a", maxConversionBody) + `"}]}}`
	rec := httptest.NewRecorder()

	conversionServer{kinds: &kindSet{}}.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/convert", strings.NewReader(body)))

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d", rec.Code)
	}
}

func TestAConversionBodyUnderTheCapIsServed(t *testing.T) {
	rec := httptest.NewRecorder()

	conversionServer{kinds: &kindSet{}}.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/convert", strings.NewReader(`{"request":{"uid":"x","desiredAPIVersion":"v1","objects":[]}}`)))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
}

func TestAWebhookInformerWarmsOnFollowersToo(t *testing.T) {
	runnable := warmWebhookInformer(nil, &corev1.ConfigMap{})

	elected, ok := runnable.(manager.LeaderElectionRunnable)

	if !ok || elected.NeedLeaderElection() {
		t.Fatalf("runnable = %T, leader election needed = %v", runnable, !ok || elected.NeedLeaderElection())
	}
}

func TestAWebhookKindReadFindsAnObjectThatTheCacheHasNotSeenYet(t *testing.T) {
	gvk := corev1.SchemeGroupVersion.WithKind("ConfigMap")
	allowed := &corev1.ConfigMap{Name: "allowed", Namespace: "caches"}
	api := configMapClient(allowed)
	r := admissionReaderOver(configMapClient(), api, true)
	r.binding.kindReads = []kindRead{{gvk: gvk}}
	r.mapper = api.RESTMapper()
	r.cache = configMapClient()

	got, err := r.kindGetter(&readRun{})(t.Context(), gvk, "allowed", "caches")

	if err != nil || got == nil || got.GetName() != "allowed" {
		t.Fatalf("got=%v err=%v", got, err)
	}
}

func TestACertificateFolderIsRemovedWhenTheCertificateSyncStops(t *testing.T) {
	store, err := newCertStore()
	if err != nil {
		t.Fatal(err)
	}
	sync := &certSync{store: store, cfg: &rest.Config{Host: "http://127.0.0.1:1"}, key: types.NamespacedName{Namespace: "ops", Name: "hook-certs"}, scheme: Options{}.Scheme()}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	_ = sync.Start(ctx)

	if _, err := os.Stat(store.dir); !os.IsNotExist(err) {
		t.Fatalf("folder still there: %v", err)
	}
}

func TestACertificateThatCannotBeLoadedIsLogged(t *testing.T) {
	store, err := newCertStore()
	if err != nil {
		t.Fatal(err)
	}
	sync := &certSync{store: store, key: types.NamespacedName{Namespace: "ops", Name: "hook-certs"}}
	broken := &corev1.Secret{Data: map[string][]byte{certFile: []byte("not a certificate"), keyFile: []byte("not a key")}}

	out := logsOf(t, func() { sync.loadSecret(broken) })

	if !strings.Contains(out, "load the webhook certificate") || !strings.Contains(out, "ops/hook-certs") {
		t.Fatalf("log = %q", out)
	}
}

func TestAnOpenWebhookListenerNeedsNoPortCheck(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	given := WithWebhookListener(t.Context(), WebhookListener{Listener: l})
	byPort := WithWebhookListener(t.Context(), WebhookListener{Port: 9443})

	if !hasOpenListener(given) || hasOpenListener(byPort) {
		t.Fatalf("given=%v byPort=%v", hasOpenListener(given), hasOpenListener(byPort))
	}
}

func TestAnEventForAnObjectWithoutANameIsNamedAfterItsGenerateNameOrItsKind(t *testing.T) {
	h := &admissionHandler{reader: admissionReaderOver(configMapClient(), configMapClient(), true)}
	for name, tc := range map[string]struct {
		obj  *corev1.ConfigMap
		want string
	}{
		"name":         {&corev1.ConfigMap{Name: "theme"}, "theme-"},
		"generateName": {&corev1.ConfigMap{GenerateName: "theme"}, "theme-"},
		"kind":         {&corev1.ConfigMap{}, "configmap-"},
	} {
		ev, err := h.newEvent(tc.obj, Event{Reason: "R"}, "m")

		if err != nil || ev.GenerateName != tc.want {
			t.Errorf("%s: generateName = %q, err = %v", name, ev.GenerateName, err)
		}
	}
}
