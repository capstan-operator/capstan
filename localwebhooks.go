package operator

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"time"

	admissionregistrationv1 "k8s.io/api/admissionregistration/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/yaml"

	"github.com/capstan-operator/capstan/crd"
)

const (
	localCAFile    = "ca.crt"
	localCAKeyFile = "ca.key"
	localCertLife  = 365 * 24 * time.Hour
	localCertSlack = 24 * time.Hour
)

type localWebhooks struct {
	url     string
	caCerts []byte
}

func (l localWebhooks) clientConfig(path string) admissionregistrationv1.WebhookClientConfig {
	url := l.url + path

	return admissionregistrationv1.WebhookClientConfig{URL: &url, CABundle: l.caCerts}
}

func (l localWebhooks) customResourceDefinitions(defs []*apiextensionsv1.CustomResourceDefinition) []*apiextensionsv1.CustomResourceDefinition {
	for _, def := range defs {
		if def.Spec.Conversion == nil || def.Spec.Conversion.Webhook == nil {
			continue
		}
		path := crd.ConversionPath
		if svc := def.Spec.Conversion.Webhook.ClientConfig.Service; svc != nil && svc.Path != nil {
			path = *svc.Path
		}
		url := l.url + path
		def.Spec.Conversion.Webhook.ClientConfig = &apiextensionsv1.WebhookClientConfig{URL: &url, CABundle: l.caCerts}
	}

	return defs
}

func (l localWebhooks) configurations(validating *admissionregistrationv1.ValidatingWebhookConfiguration, mutating *admissionregistrationv1.MutatingWebhookConfiguration) {
	if validating != nil {
		for i := range validating.Webhooks {
			validating.Webhooks[i].ClientConfig = l.clientConfig(*validating.Webhooks[i].ClientConfig.Service.Path)
		}
	}
	if mutating != nil {
		for i := range mutating.Webhooks {
			mutating.Webhooks[i].ClientConfig = l.clientConfig(*mutating.Webhooks[i].ClientConfig.Service.Path)
		}
	}
}

func localInstallData(opts Options, l localWebhooks) ([]byte, error) {
	defs, err := CustomResourceDefinitions(opts, crd.ConversionService{Name: opts.Name, Namespace: opts.Name})
	if err != nil {
		return nil, err
	}
	validating, mutating, err := WebhookConfigurations(opts, opts.Name, opts.Name)
	if err != nil {
		return nil, err
	}
	l.configurations(validating, mutating)

	var docs [][]byte
	for _, def := range l.customResourceDefinitions(defs) {
		doc, err := crd.YAML(def)
		if err != nil {
			return nil, err
		}
		docs = append(docs, doc)
	}
	var configs []runtime.Object
	if validating != nil {
		configs = append(configs, validating)
	}
	if mutating != nil {
		configs = append(configs, mutating)
	}
	for _, obj := range configs {
		fields, err := runtime.DefaultUnstructuredConverter.ToUnstructured(obj)
		if err != nil {
			return nil, err
		}
		doc, err := yaml.Marshal(fields)
		if err != nil {
			return nil, err
		}
		docs = append(docs, doc)
	}

	return bytes.Join(docs, []byte("---\n")), nil
}

func hasWebhooks(opts Options) (bool, error) {
	need, err := webhooksOf(opts)
	if err != nil {
		return false, err
	}

	return need.any(), nil
}

func removeLocalWebhooks(ctx context.Context, cfg *rest.Config, opts Options) error {
	return deleteWebhookConfigurations(ctx, cfg, opts, &admissionregistrationv1.ValidatingWebhookConfiguration{Name: opts.Name}, &admissionregistrationv1.MutatingWebhookConfiguration{Name: opts.Name})
}

func staleLocalWebhooks(opts Options) ([]client.Object, error) {
	validating, mutating, err := WebhookConfigurations(opts, opts.Name, opts.Name)
	if err != nil {
		return nil, err
	}
	var stale []client.Object
	if validating == nil {
		stale = append(stale, &admissionregistrationv1.ValidatingWebhookConfiguration{Name: opts.Name})
	}
	if mutating == nil {
		stale = append(stale, &admissionregistrationv1.MutatingWebhookConfiguration{Name: opts.Name})
	}

	return stale, nil
}

func removeStaleLocalWebhooks(ctx context.Context, cfg *rest.Config, opts Options) error {
	stale, err := staleLocalWebhooks(opts)
	if err != nil {
		return err
	}

	return deleteWebhookConfigurations(ctx, cfg, opts, stale...)
}

func deleteWebhookConfigurations(ctx context.Context, cfg *rest.Config, opts Options, objs ...client.Object) error {
	cl, err := client.New(cfg, client.Options{Scheme: opts.Scheme()})
	if err != nil {
		return err
	}
	for _, obj := range objs {
		if err := cl.Delete(ctx, obj); err != nil && !apierrors.IsNotFound(err) {
			return fmt.Errorf("delete %T %s: %w", obj, obj.GetName(), err)
		}
	}

	return nil
}

func ensureLocalCertificates(dir, host string, now time.Time) ([]byte, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	ca, caKey, err := localCA(dir, now)
	if err != nil {
		return nil, err
	}
	if localLeafServes(dir, host, ca, now) {
		return pemOf("CERTIFICATE", ca.Raw), nil
	}

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	template := &x509.Certificate{
		SerialNumber: serial(),
		Subject:      pkix.Name{CommonName: host},
		NotBefore:    now.Add(-localCertSlack),
		NotAfter:     now.Add(localCertLife),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	if ip := net.ParseIP(host); ip != nil {
		template.IPAddresses = []net.IP{ip}
	} else {
		template.DNSNames = []string{host}
	}
	der, err := x509.CreateCertificate(rand.Reader, template, ca, &key.PublicKey, caKey)
	if err != nil {
		return nil, err
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(dir, certFile), pemOf("CERTIFICATE", der), 0o600); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(dir, keyFile), pemOf("EC PRIVATE KEY", keyDER), 0o600); err != nil {
		return nil, err
	}

	return pemOf("CERTIFICATE", ca.Raw), nil
}

func localCA(dir string, now time.Time) (*x509.Certificate, *ecdsa.PrivateKey, error) {
	if ca, key, err := readLocalCA(dir, now); err == nil {
		return ca, key, nil
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	template := &x509.Certificate{
		SerialNumber:          serial(),
		Subject:               pkix.Name{CommonName: "operator dev webhooks"},
		NotBefore:             now.Add(-localCertSlack),
		NotAfter:              now.Add(localCertLife),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return nil, nil, err
	}
	ca, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, nil, err
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, nil, err
	}
	if err := os.WriteFile(filepath.Join(dir, localCAFile), pemOf("CERTIFICATE", der), 0o600); err != nil {
		return nil, nil, err
	}
	if err := os.WriteFile(filepath.Join(dir, localCAKeyFile), pemOf("EC PRIVATE KEY", keyDER), 0o600); err != nil {
		return nil, nil, err
	}

	return ca, key, nil
}

func readLocalCA(dir string, now time.Time) (*x509.Certificate, *ecdsa.PrivateKey, error) {
	ca, err := readCertificate(filepath.Join(dir, localCAFile))
	if err != nil {
		return nil, nil, err
	}
	if now.Add(localCertSlack).After(ca.NotAfter) {
		return nil, nil, errors.New("the CA is about to expire")
	}
	data, err := os.ReadFile(filepath.Join(dir, localCAKeyFile))
	if err != nil {
		return nil, nil, err
	}
	block, _ := pem.Decode(data)
	if block == nil {
		return nil, nil, errors.New("the CA key is not PEM")
	}
	key, err := x509.ParseECPrivateKey(block.Bytes)
	if err != nil {
		return nil, nil, err
	}
	if _, err := tls.LoadX509KeyPair(filepath.Join(dir, localCAFile), filepath.Join(dir, localCAKeyFile)); err != nil {
		return nil, nil, fmt.Errorf("the CA and its key do not match: %w", err)
	}

	return ca, key, nil
}

func localLeafServes(dir, host string, ca *x509.Certificate, now time.Time) bool {
	leaf, err := readCertificate(filepath.Join(dir, certFile))
	if err != nil {
		return false
	}
	if _, err := tls.LoadX509KeyPair(filepath.Join(dir, certFile), filepath.Join(dir, keyFile)); err != nil {
		return false
	}
	pool := x509.NewCertPool()
	pool.AddCert(ca)
	_, err = leaf.Verify(x509.VerifyOptions{DNSName: host, Roots: pool, CurrentTime: now.Add(localCertSlack)})

	return err == nil
}

func readCertificate(path string) (*x509.Certificate, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	block, _ := pem.Decode(data)
	if block == nil {
		return nil, fmt.Errorf("%s is not PEM", path)
	}

	return x509.ParseCertificate(block.Bytes)
}

func pemOf(kind string, der []byte) []byte {
	return pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: der})
}

func serial() *big.Int {
	n, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	if err != nil {
		panic(err)
	}

	return n
}
