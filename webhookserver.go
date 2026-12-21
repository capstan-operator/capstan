package operator

import (
	"context"
	"crypto/tls"
	"fmt"
	"log/slog"
	"net"

	"github.com/open-policy-agent/cert-controller/pkg/rotator"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/manager"
	"sigs.k8s.io/controller-runtime/pkg/webhook"

	"github.com/capstan-operator/capstan/crd"
)

// WebhookListener is where the operator serves webhooks. Without a CertDir it makes its own CA. A Listener that is already open is served as it is, so no other process can take its port first.
type WebhookListener struct {
	Host     string
	Port     int
	CertDir  string
	Listener net.Listener
}

type listenerKey struct{}

// WithWebhookListener returns ctx for a local run that serves its webhooks on the listener.
func WithWebhookListener(ctx context.Context, l WebhookListener) context.Context {
	return context.WithValue(ctx, listenerKey{}, l)
}

func listenerFrom(ctx context.Context) (WebhookListener, bool) {
	if l, ok := ctx.Value(listenerKey{}).(WebhookListener); ok {
		return l, true
	}
	if isLocal(ctx) {
		return WebhookListener{}, false
	}
	if p, ok := portsFrom(ctx); ok {
		return WebhookListener{Port: p.webhook}, p.webhook > 0
	}

	return WebhookListener{Port: webhookPort}, true
}

type webhooksNeeded struct {
	groups      []*webhookGroup
	definitions []*apiextensionsv1.CustomResourceDefinition
}

func (n webhooksNeeded) any() bool {
	return len(n.groups) > 0 || len(conversionNames(n.definitions)) > 0
}

func (n webhooksNeeded) has(phase webhookPhase) bool {
	for _, g := range n.groups {
		if g.phase == phase {
			return true
		}
	}

	return false
}

func webhooksOf(opts Options) (webhooksNeeded, error) {
	groups, err := webhookGroups(opts)
	if err != nil {
		return webhooksNeeded{}, err
	}
	defs, err := CustomResourceDefinitions(opts, crd.ConversionService{})
	if err != nil {
		return webhooksNeeded{}, err
	}

	return webhooksNeeded{groups: groups, definitions: defs}, nil
}

const webhooksOffLocal = "webhooks are off with --local: pass --webhook-cert-dir, or use operator dev, to serve them"

func warnWebhooksOff(ctx context.Context, need webhooksNeeded) {
	if _, serving := listenerFrom(ctx); !serving && isLocal(ctx) && need.any() {
		slog.WarnContext(ctx, webhooksOffLocal)
	}
}

func webhookServerFor(ctx context.Context, store *certStore) webhook.Server {
	l, ok := listenerFrom(ctx)
	if !ok {
		return webhook.NewServer(webhook.Options{Port: -1})
	}
	if l.Listener != nil {
		return newListenerServer(l.Listener, store)
	}
	if l.CertDir != "" {
		return webhook.NewServer(webhook.Options{Host: l.Host, Port: l.Port, CertDir: l.CertDir})
	}

	return webhook.NewServer(webhook.Options{
		Host:    l.Host,
		Port:    l.Port,
		TLSOpts: []func(*tls.Config){func(c *tls.Config) { c.GetCertificate = store.GetCertificate }},
	})
}

type webhookCerts struct {
	store *certStore
	gate  chan struct{}
	id    webhookIdentity
}

func addWebhooks(mgr manager.Manager, opts Options, router *Router, need webhooksNeeded, certs webhookCerts) error {
	server := mgr.GetWebhookServer()
	declared := declaredBinding(router)
	kinds := opts.mustKinds()
	for _, g := range need.groups {
		server.Register(g.path(), tracedWebhook(g.path(), newAdmissionHandler(g, mgr, declared, identityOf(opts).namespace)))
	}
	for _, w := range *router.webhooks {
		for _, k := range w.reads {
			if err := mgr.Add(warmWebhookInformer(mgr, k.new())); err != nil {
				return err
			}
		}
		for _, k := range w.kindReads {
			u := &unstructured.Unstructured{}
			u.SetGroupVersionKind(k.gvk)
			if err := mgr.Add(warmWebhookInformer(mgr, u)); err != nil {
				return err
			}
		}
	}
	if len(conversionNames(need.definitions)) > 0 {
		server.Register(crd.ConversionPath, tracedWebhook(crd.ConversionPath, conversionServer{kinds: kinds}))
	}
	if certs.store == nil {
		return nil
	}

	return addCertificates(mgr, opts, certs.id, certs.store, certs.gate, rotatorTargets(opts, need))
}

type warmer struct{ manager.Runnable }

func (warmer) NeedLeaderElection() bool { return false }

func warmWebhookInformer(mgr manager.Manager, obj client.Object) manager.Runnable {
	return warmer{warmInformer(mgr, obj)}
}

func rotatorTargets(opts Options, need webhooksNeeded) []rotator.WebhookInfo {
	var out []rotator.WebhookInfo
	if need.has(validatingPhase) {
		out = append(out, rotator.WebhookInfo{Name: opts.Name, Type: rotator.Validating})
	}
	if need.has(mutatingPhase) {
		out = append(out, rotator.WebhookInfo{Name: opts.Name, Type: rotator.Mutating})
	}
	for _, name := range conversionNames(need.definitions) {
		out = append(out, rotator.WebhookInfo{Name: name, Type: rotator.CRDConversion})
	}

	return out
}

func prepareCertificates(ctx context.Context, cfg *rest.Config, opts Options, need webhooksNeeded) (*certStore, webhookIdentity, error) {
	listener, serving := listenerFrom(ctx)
	if !serving || listener.CertDir != "" || !need.any() {
		return nil, webhookIdentity{}, nil
	}
	id := identityOf(opts)
	store, err := newCertStore()
	if err != nil {
		return nil, id, err
	}
	if err := ensureCertSecret(ctx, cfg, id.secret(), opts); err != nil {
		return nil, id, fmt.Errorf("webhook certificates: %w", err)
	}

	return store, id, nil
}
