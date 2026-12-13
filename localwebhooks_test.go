package operator

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	admissionregistrationv1 "k8s.io/api/admissionregistration/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/utils/ptr"
)

func lanternWebhookOptions() Options {
	return Options{
		Name: "lights",
		Controllers: func(c *Router, _ *Config) {
			c.Validate(func(*Request, *Lantern, *Lantern) error { return nil })
			c.Mutate(func(*Request, *Lantern) {})
		},
	}
}

func decodeAll(t *testing.T, data []byte) []map[string]any {
	t.Helper()
	var docs []map[string]any
	d := yaml.NewYAMLOrJSONDecoder(bytes.NewReader(data), 4096)
	for {
		doc := map[string]any{}
		if err := d.Decode(&doc); err != nil {
			return docs
		}
		docs = append(docs, doc)
	}
}

func TestLocalInstallPointsEveryWebhookAtTheURLWithTheCABundleAndDropsTheService(t *testing.T) {
	data, err := localInstallData(lanternWebhookOptions(), localWebhooks{url: "https://192.168.65.254:9443", caCerts: []byte("CA")})
	if err != nil {
		t.Fatal(err)
	}

	got := map[string]map[string]any{}
	for _, doc := range decodeAll(t, data) {
		got[doc["kind"].(string)] = doc
	}
	for kind, path := range map[string]string{
		"ValidatingWebhookConfiguration": "/validate/light.example.com/v1/lantern",
		"MutatingWebhookConfiguration":   "/mutate/light.example.com/v1/lantern",
	} {
		hook := got[kind]["webhooks"].([]any)[0].(map[string]any)["clientConfig"].(map[string]any)
		if hook["url"] != "https://192.168.65.254:9443"+path || hook["caBundle"] == nil || hook["service"] != nil {
			t.Errorf("%s clientConfig = %v", kind, hook)
		}
	}
	if got["CustomResourceDefinition"] == nil {
		t.Errorf("kinds = %v", got)
	}
}

func TestLocalInstallWritesNoWebhookConfigurationForAnOperatorWithoutHandlers(t *testing.T) {
	data, err := localInstallData(lanternOptions(), localWebhooks{url: "https://host:9443", caCerts: []byte("CA")})
	if err != nil {
		t.Fatal(err)
	}

	for _, doc := range decodeAll(t, data) {
		if strings.HasSuffix(doc["kind"].(string), "WebhookConfiguration") {
			t.Errorf("wrote a %s", doc["kind"])
		}
	}
}

func TestLocalCRDConversionUsesTheURLAndKeepsTheConversionPath(t *testing.T) {
	def := &apiextensionsv1.CustomResourceDefinition{}
	def.Spec.Conversion = &apiextensionsv1.CustomResourceConversion{
		Strategy: apiextensionsv1.WebhookConverter,
		Webhook: &apiextensionsv1.WebhookConversion{ClientConfig: &apiextensionsv1.WebhookClientConfig{
			Service: &apiextensionsv1.ServiceReference{Name: "svc", Namespace: "ns", Path: ptr.To("/convert")},
		}},
	}
	plain := &apiextensionsv1.CustomResourceDefinition{}

	out := localWebhooks{url: "https://host:9443", caCerts: []byte("CA")}.customResourceDefinitions([]*apiextensionsv1.CustomResourceDefinition{def, plain})

	cc := out[0].Spec.Conversion.Webhook.ClientConfig
	if *cc.URL != "https://host:9443/convert" || cc.Service != nil || string(cc.CABundle) != "CA" {
		t.Errorf("clientConfig = %+v", cc)
	}
	if out[1].Spec.Conversion != nil {
		t.Errorf("a CRD without conversion got %+v", out[1].Spec.Conversion)
	}
}

func TestLocalWebhooksOfAnOperatorWithoutHandlersAreNotNeeded(t *testing.T) {
	have, err := hasWebhooks(lanternOptions())
	if err != nil || have {
		t.Fatalf("have=%v err=%v", have, err)
	}
	have, err = hasWebhooks(lanternWebhookOptions())
	if err != nil || !have {
		t.Fatalf("have=%v err=%v", have, err)
	}
}

func TestLocalCertificateIsSignedByTheReturnedCAForTheHost(t *testing.T) {
	for _, host := range []string{"host.docker.internal", "172.18.0.1"} {
		dir := t.TempDir()

		ca, err := ensureLocalCertificates(dir, host, time.Now())
		if err != nil {
			t.Fatal(err)
		}

		if err := verifyServed(dir, host, ca); err != nil {
			t.Errorf("%s: %v", host, err)
		}
	}
}

func verifyServed(dir, host string, ca []byte) error {
	pair, err := tls.LoadX509KeyPair(filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key"))
	if err != nil {
		return err
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		return err
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(ca)
	_, err = leaf.Verify(x509.VerifyOptions{DNSName: host, Roots: pool, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}})

	return err
}

func TestLocalCertificatesAreKeptWhileTheHostStaysAndRenewedForANewHost(t *testing.T) {
	dir := t.TempDir()
	first, _ := ensureLocalCertificates(dir, "host.docker.internal", time.Now())
	crt, _ := os.ReadFile(filepath.Join(dir, "tls.crt"))

	second, _ := ensureLocalCertificates(dir, "host.docker.internal", time.Now())
	again, _ := os.ReadFile(filepath.Join(dir, "tls.crt"))
	third, err := ensureLocalCertificates(dir, "172.18.0.1", time.Now())

	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(crt, again) || !bytes.Equal(first, second) {
		t.Error("the certificate changed for the same host")
	}
	if !bytes.Equal(first, third) {
		t.Error("the CA changed for a new host")
	}
	if err := verifyServed(dir, "172.18.0.1", third); err != nil {
		t.Error(err)
	}
}

func TestAnExpiredLocalCertificateIsRenewed(t *testing.T) {
	dir := t.TempDir()
	if _, err := ensureLocalCertificates(dir, "host.docker.internal", time.Now().Add(-2*localCertLife)); err != nil {
		t.Fatal(err)
	}

	ca, err := ensureLocalCertificates(dir, "host.docker.internal", time.Now())

	if err != nil {
		t.Fatal(err)
	}
	if err := verifyServed(dir, "host.docker.internal", ca); err != nil {
		t.Error(err)
	}
}

func TestRunTakesTheCertDirFlagOutOfTheArguments(t *testing.T) {
	rest, dir := withoutFlagValue([]string{"--local", "--webhook-cert-dir=bin/dev/w", "--webhook-port=9443"}, "webhook-cert-dir")

	if dir != "bin/dev/w" || strings.Join(rest, " ") != "--local --webhook-port=9443" {
		t.Fatalf("rest=%v dir=%q", rest, dir)
	}
}

func TestLocalWebhooksPatchOnlyTheClientConfig(t *testing.T) {
	path := "/validate/g/v1/k"
	cfg := &admissionregistrationv1.ValidatingWebhookConfiguration{Webhooks: []admissionregistrationv1.ValidatingWebhook{{
		Name:          "k.g.op",
		ClientConfig:  admissionregistrationv1.WebhookClientConfig{Service: &admissionregistrationv1.ServiceReference{Path: &path}},
		FailurePolicy: ptr.To(admissionregistrationv1.Fail),
	}}}

	localWebhooks{url: "https://h:1", caCerts: []byte("CA")}.configurations(cfg, nil)

	w := cfg.Webhooks[0]
	if *w.ClientConfig.URL != "https://h:1/validate/g/v1/k" || *w.FailurePolicy != admissionregistrationv1.Fail {
		t.Errorf("webhook = %+v", w)
	}
}
