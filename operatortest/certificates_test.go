package operatortest_test

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"strconv"
	"testing"
	"time"

	admissionregistrationv1 "k8s.io/api/admissionregistration/v1"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/operatortest/internal/fixture"
)

func loopbackListener(t *testing.T) net.Listener {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })

	return l
}

func waitFor(t *testing.T, what string, check func() (bool, string)) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		ok, seen := check()
		if ok {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s did not hold, last seen: %s", what, seen)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func TestAnOperatorWithWebhooksMakesItsOwnCAAndInjectsItIntoTheWebhookConfiguration(t *testing.T) {
	listener := loopbackListener(t)
	port := listener.Addr().(*net.TCPAddr).Port
	opts := webhooksOf(func(c *operator.Router) {
		c.Validate(func(r *operator.Request, s, old *fixture.Cache) error { return nil })
	})
	cluster := cachesWith(t, func(c *operator.Router) {})
	namespace := cluster.Namespace()
	t.Setenv("POD_NAMESPACE", namespace)
	validating, _, err := operator.WebhookConfigurations(opts, "caches", namespace)
	if err != nil {
		t.Fatal(err)
	}
	api := cluster.Client()
	if err := api.Create(t.Context(), validating); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = api.Delete(context.WithoutCancel(t.Context()), validating) })

	served := make(chan error, 1)
	t.Cleanup(func() {
		if err := <-served; err != nil && !errors.Is(err, context.Canceled) {
			t.Errorf("serve: %v", err)
		}
	})
	go func() {
		served <- operator.Serve(operator.WithWebhookListener(operator.Local(t.Context()), operator.WebhookListener{Listener: listener}), opts, cluster.RESTConfig())
	}()

	var ca []byte
	waitFor(t, "the CA bundle in the webhook configuration", func() (bool, string) {
		var got admissionregistrationv1.ValidatingWebhookConfiguration
		if err := api.Get(t.Context(), client.ObjectKey{Name: "caches"}, &got); err != nil {
			return false, err.Error()
		}
		ca = got.Webhooks[0].ClientConfig.CABundle

		return len(ca) > 0, "empty"
	})

	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(ca) {
		t.Fatal("the CA bundle is not a certificate")
	}
	var secret corev1.Secret
	if err := api.Get(t.Context(), client.ObjectKey{Namespace: namespace, Name: "caches-certs"}, &secret); err != nil || len(secret.Data["tls.crt"]) == 0 {
		t.Fatalf("certificate secret: %v", err)
	}
	waitFor(t, "the webhook server to present a certificate the CA signed for its Service", func() (bool, string) {
		conn, err := tls.DialWithDialer(&net.Dialer{Timeout: time.Second}, "tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), &tls.Config{RootCAs: pool, ServerName: "caches." + namespace + ".svc"})
		if err != nil {
			return false, err.Error()
		}

		return conn.Close() == nil, ""
	})
}
