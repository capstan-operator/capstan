package operator

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net"
	"net/http"
	"strings"
	"time"

	coordinationv1 "k8s.io/api/coordination/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/healthz"

	"github.com/capstan-operator/capstan/date"
	"github.com/capstan-operator/capstan/internal/scope"
)

const (
	explainPath  = "/debug/explain"
	subjectsPath = "/debug/explain/subjects"
)

const (
	errNotLeader = "not the leader"
	errNoTrace   = "no trace"
)

// ExplainError is the body of a failed explain request.
type ExplainError struct {
	Error  string `json:"error"`
	Leader string `json:"leader,omitempty"`
}

// SubjectList is what the subjects endpoint returns.
type SubjectList struct {
	Now      time.Time      `json:"now"`
	Subjects []TraceSubject `json:"subjects"`
}

type servedPart int

const (
	servesAll servedPart = iota
	servesProbes
	servesDebug
)

type healthServer struct {
	addr    string
	part    servedPart
	store   *traceStore
	elected func() bool
	ready   map[string]healthz.Checker
	leader  func(ctx context.Context) string
	now     func() time.Time
}

func (h *healthServer) handler() http.Handler {
	mux := http.NewServeMux()
	if h.part != servesDebug {
		h.probes(mux)
	}
	if h.part != servesProbes {
		mux.HandleFunc("GET "+explainPath, h.explain)
		mux.HandleFunc("GET "+subjectsPath, h.subjects)
	}

	return mux
}

func (h *healthServer) probes(mux *http.ServeMux) {
	probe := func(path, name string, extra map[string]healthz.Checker) {
		checks := map[string]healthz.Checker{name: healthz.Ping}
		maps.Copy(checks, extra)
		handler := http.StripPrefix(path, &healthz.Handler{Checks: checks})
		mux.Handle(path, handler)
		mux.Handle(path+"/", handler)
	}
	probe("/healthz", "healthz", nil)
	probe("/readyz", "readyz", h.ready)
}

func (h *healthServer) Start(ctx context.Context) error {
	l, err := net.Listen("tcp", h.addr)
	if err != nil {
		return err
	}
	srv := &http.Server{Handler: h.handler(), ReadHeaderTimeout: 10 * time.Second}
	done := make(chan struct{})
	go func() {
		defer close(done)
		<-ctx.Done()
		stop, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(stop)
	}()
	if err := srv.Serve(l); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	<-done

	return nil
}

// ExplainHandler serves the explain endpoints for the application of ctx, as the leader.
func ExplainHandler(ctx context.Context) http.Handler {
	app := scope.Get[*application](ctx, "operator.ExplainHandler")
	h := &healthServer{store: app.traces, elected: func() bool { return true }, now: func() time.Time { return date.Now(ctx) }}

	return h.handler()
}

func (h *healthServer) NeedLeaderElection() bool { return false }

func (h *healthServer) refuse(w http.ResponseWriter, r *http.Request) bool {
	if h.elected() {
		return false
	}
	reply(w, http.StatusServiceUnavailable, ExplainError{Error: errNotLeader, Leader: h.leader(r.Context())})

	return true
}

func (h *healthServer) explain(w http.ResponseWriter, r *http.Request) {
	if h.refuse(w, r) {
		return
	}
	q := r.URL.Query()
	kind, name := q.Get("kind"), q.Get("name")
	if kind == "" || name == "" {
		reply(w, http.StatusBadRequest, ExplainError{Error: "kind and name are required"})

		return
	}
	found, ok, err := h.store.find(kind, q.Get("group"), q.Get("namespace"), name)
	if err != nil {
		reply(w, http.StatusConflict, ExplainError{Error: err.Error()})

		return
	}
	if !ok {
		reply(w, http.StatusNotFound, ExplainError{Error: errNoTrace})

		return
	}
	found.Now = h.now()
	reply(w, http.StatusOK, found)
}

func (h *healthServer) subjects(w http.ResponseWriter, r *http.Request) {
	if h.refuse(w, r) {
		return
	}
	reply(w, http.StatusOK, SubjectList{Now: h.now(), Subjects: h.store.subjectsOf(r.URL.Query().Get("kind"), r.URL.Query().Get("group"))})
}

func reply(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func leaderOf(reader client.Reader, namespace, name string) func(ctx context.Context) string {
	return func(ctx context.Context) string {
		ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		lease := &coordinationv1.Lease{}
		if err := reader.Get(ctx, client.ObjectKey{Namespace: namespace, Name: name}, lease); err != nil || lease.Spec.HolderIdentity == nil {
			return ""
		}

		return podOfHolder(*lease.Spec.HolderIdentity)
	}
}

func podOfHolder(identity string) string {
	pod, _, _ := strings.Cut(identity, "_")

	return pod
}
