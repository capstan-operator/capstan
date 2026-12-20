package operator

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/open-policy-agent/cert-controller/pkg/rotator"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/rest"
	toolscache "k8s.io/client-go/tools/cache"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/manager"
)

const (
	webhookPort         = 9443
	serviceAccountSpace = "/var/run/secrets/kubernetes.io/serviceaccount/namespace"
	certFile            = "tls.crt"
	keyFile             = "tls.key"
)

type webhookIdentity struct {
	service   string
	namespace string
}

func identityOf(opts Options) webhookIdentity {
	id := webhookIdentity{service: opts.Name, namespace: opts.Name}
	if service := opts.setting("WEBHOOK_SERVICE"); service != "" {
		id.service = service
	}
	if ns := opts.setting("POD_NAMESPACE"); ns != "" {
		id.namespace = ns
	} else if data, err := os.ReadFile(serviceAccountSpace); err == nil && strings.TrimSpace(string(data)) != "" {
		id.namespace = strings.TrimSpace(string(data))
	}

	return id
}

func (id webhookIdentity) secret() types.NamespacedName {
	return types.NamespacedName{Namespace: id.namespace, Name: id.service + "-certs"}
}

type certStore struct {
	dir    string
	loaded chan struct{}
	once   sync.Once

	mu   sync.RWMutex
	cert *tls.Certificate
	last []byte
}

func newCertStore() (*certStore, error) {
	dir, err := os.MkdirTemp("", "webhook-certs-")
	if err != nil {
		return nil, fmt.Errorf("a folder for the webhook certificates: %w", err)
	}

	return &certStore{dir: dir, loaded: make(chan struct{})}, nil
}

func (s *certStore) GetCertificate(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.cert == nil {
		return nil, errors.New("the webhook certificate is not ready")
	}

	return s.cert, nil
}

func (s *certStore) Ready(*http.Request) error {
	_, err := s.GetCertificate(nil)

	return err
}

func (s *certStore) load(secret *corev1.Secret) (bool, error) {
	crt, key := secret.Data[certFile], secret.Data[keyFile]
	if len(crt) == 0 || len(key) == 0 {
		return false, nil
	}
	s.mu.RLock()
	same := bytes.Equal(s.last, crt)
	s.mu.RUnlock()
	if same {
		return false, nil
	}
	pair, err := tls.X509KeyPair(crt, key)
	if err != nil {
		return false, err
	}
	if err := os.WriteFile(filepath.Join(s.dir, certFile), crt, 0o600); err != nil {
		return false, err
	}
	if err := os.WriteFile(filepath.Join(s.dir, keyFile), key, 0o600); err != nil {
		return false, err
	}
	s.mu.Lock()
	s.cert, s.last = &pair, crt
	s.mu.Unlock()
	s.once.Do(func() { close(s.loaded) })

	return true, nil
}

type certSync struct {
	store  *certStore
	cfg    *rest.Config
	key    types.NamespacedName
	scheme *runtime.Scheme
}

func (c *certSync) NeedLeaderElection() bool { return false }

func (c *certSync) loadSecret(obj any) {
	secret, ok := obj.(*corev1.Secret)
	if !ok {
		return
	}
	if _, err := c.store.load(secret); err != nil {
		slog.Error("load the webhook certificate", "secret", c.key.String(), "error", err)
	}
}

func (c *certSync) Start(ctx context.Context) error {
	defer func() { _ = os.RemoveAll(c.store.dir) }()
	secrets, err := cache.New(c.cfg, cache.Options{
		Scheme:            c.scheme,
		DefaultNamespaces: map[string]cache.Config{c.key.Namespace: {}},
		ByObject: map[client.Object]cache.ByObject{
			&corev1.Secret{}: {Field: fields.OneTermEqualSelector("metadata.name", c.key.Name)},
		},
	})
	if err != nil {
		return err
	}
	informer, err := secrets.GetInformer(ctx, &corev1.Secret{}, cache.BlockUntilSynced(false))
	if err != nil {
		return err
	}
	load := c.loadSecret
	if _, err := informer.AddEventHandler(toolscache.ResourceEventHandlerFuncs{
		AddFunc:    load,
		UpdateFunc: func(_, obj any) { load(obj) },
	}); err != nil {
		return err
	}

	return secrets.Start(ctx)
}

func ensureCertSecret(ctx context.Context, cfg *rest.Config, key types.NamespacedName, opts Options) error {
	c, err := client.New(cfg, client.Options{Scheme: opts.Scheme()})
	if err != nil {
		return err
	}
	secret := &corev1.Secret{
		Name:      key.Name,
		Namespace: key.Namespace,
		Labels:    map[string]string{"app.kubernetes.io/name": opts.Name}}
	if err := c.Create(ctx, secret); err != nil && !apierrors.IsAlreadyExists(err) {
		return fmt.Errorf("create the Secret %s for the webhook certificates: %w", key, err)
	}

	return nil
}

func addCertificates(mgr manager.Manager, opts Options, id webhookIdentity, store *certStore, gate chan struct{}, hooks []rotator.WebhookInfo) error {
	key := id.secret()
	if err := mgr.Add(&certSync{store: store, cfg: mgr.GetConfig(), key: key, scheme: opts.Scheme()}); err != nil {
		return err
	}

	dns := fmt.Sprintf("%s.%s.svc", id.service, id.namespace)

	injected := make(chan struct{})
	if err := mgr.Add(webhooksServing(store, injected, gate)); err != nil {
		return err
	}

	return rotator.AddRotator(mgr, &rotator.CertRotator{
		SecretKey:             key,
		CertDir:               store.dir,
		CAName:                opts.Name + "-ca",
		CAOrganization:        opts.Name,
		DNSName:               dns,
		ExtraDNSNames:         []string{dns + ".cluster.local"},
		IsReady:               injected,
		Webhooks:              hooks,
		FieldOwner:            opts.Name,
		RequireLeaderElection: true,
	})
}

func webhooksServing(store *certStore, injected <-chan struct{}, gate chan struct{}) manager.Runnable {
	var once sync.Once

	return manager.RunnableFunc(func(ctx context.Context) error {
		for _, ready := range []<-chan struct{}{injected, store.loaded} {
			select {
			case <-ready:
			case <-ctx.Done():
				return nil
			}
		}
		once.Do(func() { close(gate) })
		<-ctx.Done()

		return nil
	})
}

type gatedManager struct {
	manager.Manager
	gate <-chan struct{}
}

func (g gatedManager) Add(r manager.Runnable) error {
	return g.Manager.Add(afterGate{Runnable: r, gate: g.gate})
}

type afterGate struct {
	manager.Runnable
	gate <-chan struct{}
}

func (a afterGate) Start(ctx context.Context) error {
	select {
	case <-a.gate:
	case <-ctx.Done():
		return nil
	}

	return a.Runnable.Start(ctx)
}

func (a afterGate) NeedLeaderElection() bool {
	if l, ok := a.Runnable.(manager.LeaderElectionRunnable); ok {
		return l.NeedLeaderElection()
	}

	return true
}
