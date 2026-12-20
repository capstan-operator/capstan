package operator

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-logr/logr"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/config"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
	"sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/manager"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	"github.com/capstan-operator/capstan/crd"
	"github.com/capstan-operator/capstan/date"
	"github.com/capstan-operator/capstan/internal/scope"
	"github.com/capstan-operator/capstan/schedule"
)

const (
	metricsPort = 8080
	healthPort  = 8081
	debugPort   = 8082
)

var logOnce sync.Once

func watchNamespaces(opts Options) []string {
	var namespaces []string
	for ns := range strings.SplitSeq(opts.setting("WATCH_NAMESPACE"), ",") {
		if ns = strings.TrimSpace(ns); ns != "" {
			namespaces = append(namespaces, ns)
		}
	}

	return namespaces
}

// Serve runs the controllers of opts against the cluster of cfg until ctx ends.
func Serve(ctx context.Context, opts Options, cfg *rest.Config) error {
	if !isLocal(ctx) && opts.Name == "" {
		return errors.New("leader election needs Options.Name as its lock ID")
	}
	ctx, err := Boot(ctx, opts)
	if err != nil {
		return fmt.Errorf("cannot start: %w", err)
	}
	logOnce.Do(func() { log.SetLogger(logr.FromSlogHandler(slog.Default().Handler())) })
	if err := checkRequiredServed(cfg, opts); err != nil {
		return err
	}

	need, err := webhooksOf(opts)
	if err != nil {
		return err
	}
	warnWebhooksOff(ctx, need)
	store, id, err := prepareCertificates(ctx, cfg, opts, need)
	if err != nil {
		return err
	}
	mgr, options, err := newManager(ctx, cfg, opts, need, store)
	if err != nil {
		return err
	}
	clientCtx := WithClient(ctx, mgr.GetClient())
	if err := wireControllers(ctx, mgr, cfg, opts, need, store, id); err != nil {
		return err
	}
	if err := addSchedule(clientCtx, mgr, opts); err != nil {
		return err
	}
	if err := addHealthServer(ctx, mgr, options, opts, store); err != nil {
		return err
	}
	if err := attachCluster(ctx, mgr, cfg); err != nil {
		return err
	}

	defer flushTracing(ctx)

	return mgr.Start(clientCtx)
}

func wireControllers(ctx context.Context, mgr manager.Manager, cfg *rest.Config, opts Options, need webhooksNeeded, store *certStore, id webhookIdentity) error {
	router := routerOf(opts)
	members, err := memberRegistryOf(mgr, opts, router)
	if err != nil {
		return err
	}
	if err := addIndexes(ctx, mgr, *router.bindings); err != nil {
		return err
	}
	gate := make(chan struct{})
	if err := registerBindings(ctx, mgr, store, gate, opts, router, members); err != nil {
		return err
	}
	if !need.any() {
		return nil
	}

	return addWebhooks(ctx, mgr, cfg, opts, router, need, store, gate, id)
}

func newManager(ctx context.Context, cfg *rest.Config, opts Options, need webhooksNeeded, store *certStore) (manager.Manager, manager.Options, error) {
	if err := checkPorts(servedPorts(ctx), need.any() && serves(ctx) && !hasOpenListener(ctx)); err != nil {
		return nil, manager.Options{}, err
	}
	options := managerOptions(ctx, opts)
	if need.any() {
		options.WebhookServer = webhookServerFor(ctx, store)
	}
	mgr, err := manager.New(cfg, options)

	return mgr, options, err
}

func registerBindings(ctx context.Context, mgr manager.Manager, store *certStore, gate chan struct{}, opts Options, router *Router, members *memberRegistry) error {
	controllers := mgr
	if store != nil {
		controllers = gatedManager{Manager: mgr, gate: gate}
	}
	for _, b := range *router.bindings {
		if err := b.register(ctx, controllers, opts.Name, opts.Group, members); err != nil {
			return err
		}
	}

	return nil
}

func addSchedule(clientCtx context.Context, mgr manager.Manager, opts Options) error {
	if opts.Schedule == nil {
		return nil
	}
	sched := schedule.New()
	opts.Schedule(clientCtx, sched)
	if err := sched.Check(); err != nil {
		return fmt.Errorf("schedule: %w", err)
	}
	if err := mgr.Add(sched.Runnable(clientCtx)); err != nil {
		return fmt.Errorf("register schedule: %w", err)
	}

	return nil
}

func attachCluster(ctx context.Context, mgr manager.Manager, cfg *rest.Config) error {
	executor, err := NewPodExecutor(cfg)
	if err != nil {
		return err
	}
	attachExec(ctx, executor)
	logReader, err := NewPodLogReader(cfg)
	if err != nil {
		return err
	}
	attachLogs(ctx, logReader)
	attachClient(ctx, mgr.GetClient())

	return nil
}

func addHealthServer(ctx context.Context, mgr manager.Manager, options manager.Options, opts Options, store *certStore) error {
	served := servedPorts(ctx)
	app, found := scope.Find[*application](ctx)
	if !found {
		return nil
	}
	var ready map[string]healthz.Checker
	if store != nil {
		ready = map[string]healthz.Checker{"webhook-certificates": store.Ready}
	}
	server := func(addr string, part servedPart) *healthServer {
		return &healthServer{
			ready:   ready,
			addr:    addr,
			part:    part,
			store:   app.traces,
			elected: func() bool { return isClosed(mgr.Elected()) },
			leader:  leaderOf(mgr.GetAPIReader(), options.LeaderElectionNamespace, cmp.Or(options.LeaderElectionID, opts.Name)),
			now:     func() time.Time { return date.Now(ctx) },
		}
	}
	var runnables []manager.Runnable
	if served.health > 0 {
		runnables = append(runnables, server(portAddr(served.health), servesProbes))
	}
	if served.debug > 0 {
		runnables = append(runnables, server(loopbackAddr(served.debug), servesDebug))
	}
	for _, r := range runnables {
		if err := mgr.Add(r); err != nil {
			return err
		}
	}

	return nil
}

func loopbackAddr(port int) string { return "127.0.0.1:" + strconv.Itoa(port) }

func isClosed(c <-chan struct{}) bool {
	select {
	case <-c:
		return true
	default:
		return false
	}
}

func managerOptions(ctx context.Context, opts Options) manager.Options {
	served := servedPorts(ctx)
	metricsAddr := portAddr(served.metrics)
	m := manager.Options{
		Scheme:                        opts.Scheme(),
		Metrics:                       metricsserver.Options{BindAddress: metricsAddr},
		HealthProbeBindAddress:        "0",
		LeaderElection:                !isLocal(ctx),
		LeaderElectionID:              opts.Name,
		LeaderElectionReleaseOnCancel: true,
		Controller:                    config.Controller{SkipNameValidation: new(true)},
		BaseContext:                   func() context.Context { return context.WithoutCancel(ctx) },
	}
	if !isLocal(ctx) {
		m.LeaderElectionNamespace = identityOf(opts).namespace
	}
	if namespaces := watchNamespaces(opts); len(namespaces) > 0 && !hasClusterScopedSubject(opts) {
		m.Cache = cache.Options{DefaultNamespaces: map[string]cache.Config{}}
		for _, ns := range namespaces {
			m.Cache.DefaultNamespaces[ns] = cache.Config{}
		}
	}

	return m
}

func servedPorts(ctx context.Context) ports {
	if p, ok := portsFrom(ctx); ok {
		return p
	}
	if isLocal(ctx) {
		return ports{}
	}

	return defaultPorts()
}

func defaultPorts() ports {
	return ports{metrics: metricsPort, health: healthPort, webhook: webhookPort, debug: debugPort}
}

func hasOpenListener(ctx context.Context) bool {
	l, ok := listenerFrom(ctx)

	return ok && l.Listener != nil
}

func serves(ctx context.Context) bool {
	_, ok := listenerFrom(ctx)

	return ok
}

func hasClusterScopedSubject(opts Options) bool {
	for _, b := range bindingsOf(opts) {
		subject, _, _, _ := b.kinds()
		if crd.ScopeOf(subject) == crd.Cluster {
			return true
		}
	}

	return false
}
