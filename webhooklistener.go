package operator

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"sync"
	"time"

	"sigs.k8s.io/controller-runtime/pkg/healthz"
	"sigs.k8s.io/controller-runtime/pkg/webhook"
)

var errListenerNeedsStore = errors.New("a webhook listener serves with the operator's own CA, so it cannot be combined with a CertDir")

type listenerServer struct {
	listener net.Listener
	store    *certStore
	mux      *http.ServeMux
	mu       sync.Mutex
	started  bool
}

func newListenerServer(l net.Listener, store *certStore) webhook.Server {
	return &listenerServer{listener: l, store: store, mux: http.NewServeMux()}
}

func (*listenerServer) NeedLeaderElection() bool { return false }

func (s *listenerServer) Register(path string, hook http.Handler) { s.mux.Handle(path, hook) }

func (s *listenerServer) WebhookMux() *http.ServeMux { return s.mux }

func (s *listenerServer) Start(ctx context.Context) error {
	if s.store == nil {
		_ = s.listener.Close()

		return errListenerNeedsStore
	}
	cfg := &tls.Config{NextProtos: []string{"h2"}, GetCertificate: s.store.GetCertificate}
	srv := &http.Server{Handler: s.mux, ReadHeaderTimeout: 10 * time.Second, BaseContext: func(net.Listener) context.Context { return ctx }}
	done := make(chan struct{})
	go func() {
		defer close(done)
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		_ = srv.Shutdown(shutdown)
	}()
	s.mu.Lock()
	s.started = true
	s.mu.Unlock()
	if err := srv.Serve(tls.NewListener(s.listener, cfg)); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	<-done

	return nil
}

func (s *listenerServer) StartedChecker() healthz.Checker {
	return func(*http.Request) error {
		s.mu.Lock()
		defer s.mu.Unlock()
		if !s.started {
			return errors.New("webhook server has not been started yet")
		}

		return nil
	}
}
