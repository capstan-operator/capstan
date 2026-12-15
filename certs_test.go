package operator

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/manager"
)

func certSecret(t *testing.T) *corev1.Secret {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "hook"}, NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}

	return &corev1.Secret{Data: map[string][]byte{
		certFile: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		keyFile:  pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}),
	}}
}

func TestACertificateIsReplacedWhenTheSecretHoldsAnotherOne(t *testing.T) {
	store, err := newCertStore()
	if err != nil {
		t.Fatal(err)
	}
	first, second := certSecret(t), certSecret(t)
	if changed, err := store.load(first); err != nil || !changed {
		t.Fatalf("first load: changed=%v err=%v", changed, err)
	}
	if changed, err := store.load(first); err != nil || changed {
		t.Fatalf("same secret again: changed=%v err=%v", changed, err)
	}

	changed, err := store.load(second)

	if err != nil || !changed {
		t.Fatalf("second load: changed=%v err=%v", changed, err)
	}
}

func startedWithin(started <-chan struct{}, d time.Duration) bool {
	select {
	case <-started:
		return true
	case <-time.After(d):
		return false
	}
}

func TestAControllerStartsOnlyAfterTheWebhooksAreServing(t *testing.T) {
	started := make(chan struct{})
	gate := make(chan struct{})
	runnable := afterGate{Runnable: manager.RunnableFunc(func(context.Context) error { close(started); return nil }), gate: gate}
	go func() { _ = runnable.Start(t.Context()) }()

	early := startedWithin(started, 50*time.Millisecond)
	close(gate)

	if early || !startedWithin(started, 2*time.Second) {
		t.Fatalf("started before the gate: %v", early)
	}
}

func TestAControllerThatWaitsForTheWebhooksStopsWhenTheContextEnds(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	runnable := afterGate{Runnable: manager.RunnableFunc(func(context.Context) error { t.Error("started"); return nil }), gate: make(chan struct{})}
	done := make(chan error)
	go func() { done <- runnable.Start(ctx) }()

	cancel()

	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Start did not return")
	}
}

func TestTheGateOpensOnlyWhenTheCAIsInjectedAndTheCertificateIsLoaded(t *testing.T) {
	store, err := newCertStore()
	if err != nil {
		t.Fatal(err)
	}
	injected, gate := make(chan struct{}), make(chan struct{})
	go func() { _ = webhooksServing(store, injected, gate).Start(t.Context()) }()

	close(injected)
	afterInjection := startedWithin(gate, 50*time.Millisecond)
	if _, err := store.load(certSecret(t)); err != nil {
		t.Fatal(err)
	}

	if afterInjection || !startedWithin(gate, 2*time.Second) {
		t.Fatalf("the gate was open after the injection alone: %v", afterInjection)
	}
}
