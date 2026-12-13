package operator

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"k8s.io/client-go/rest"
)

func TestThePodLogReaderAsksTheAPIServerForTheChosenContainerTailSinceAndPreviousRun(t *testing.T) {
	var path, query string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		path, query = req.URL.Path, req.URL.Query().Encode()
		_, _ = w.Write([]byte("line one\nline two\n"))
	}))
	defer server.Close()
	reader, err := NewPodLogReader(&rest.Config{Host: server.URL})
	if err != nil {
		t.Fatal(err)
	}

	out, err := reader.Logs(context.Background(), "caches", "sessions-0", LogOptions{Container: "app", TailLines: 5, Since: 90 * time.Second, Previous: true, LimitBytes: 100})

	if err != nil || out != "line one\nline two\n" {
		t.Fatalf("out = %q, err = %v", out, err)
	}
	if path != "/api/v1/namespaces/caches/pods/sessions-0/log" {
		t.Fatalf("path = %s", path)
	}
	if query != "container=app&limitBytes=100&previous=true&sinceSeconds=90&tailLines=5" {
		t.Fatalf("query = %s", query)
	}
}

func TestAFailedLogReadNamesThePod(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "container is not running", http.StatusBadRequest)
	}))
	defer server.Close()
	reader, err := NewPodLogReader(&rest.Config{Host: server.URL})
	if err != nil {
		t.Fatal(err)
	}

	_, err = reader.Logs(context.Background(), "caches", "sessions-0", LogOptions{})

	if err == nil || !strings.Contains(err.Error(), "caches/sessions-0") {
		t.Fatalf("err = %v", err)
	}
}

func TestLogsRefusesANegativeTail(t *testing.T) {
	subject := sessions()
	subject.Namespace = "caches"
	r := NewRequest(subject)

	_, err := r.Logs("pod", LogTail(-1))

	if err == nil || !strings.Contains(err.Error(), "negative") {
		t.Fatalf("err = %v", err)
	}
}

type recordedLogs struct {
	namespace string
	opts      LogOptions
}

func (r *recordedLogs) Logs(_ context.Context, namespace, _ string, opts LogOptions) (string, error) {
	r.namespace, r.opts = namespace, opts

	return "", nil
}

func logsRequest(rec *recordedLogs, namespace string) *Request {
	subject := sessions()
	subject.Namespace = namespace

	return NewRequestWithContext(WithLogs(context.Background(), rec), subject)
}

func TestLogsReadsAtMostOneMebibyteUnlessToldOtherwise(t *testing.T) {
	rec := &recordedLogs{}
	r := logsRequest(rec, "caches")

	_, _ = r.Logs("pod")
	if rec.opts.LimitBytes != 1<<20 {
		t.Fatalf("default limit = %d", rec.opts.LimitBytes)
	}

	_, _ = r.Logs("pod", LogLimitBytes(10))
	if rec.opts.LimitBytes != 10 {
		t.Fatalf("limit = %d", rec.opts.LimitBytes)
	}
}

func TestLogsReadsFromTheNamespaceGivenWithIn(t *testing.T) {
	rec := &recordedLogs{}

	_, err := logsRequest(rec, "caches").Logs("pod", In("db"))

	if err != nil || rec.namespace != "db" {
		t.Fatalf("namespace = %q, err = %v", rec.namespace, err)
	}
}

func TestLogsOfASubjectWithoutNamespaceNeedsIn(t *testing.T) {
	rec := &recordedLogs{}
	r := logsRequest(rec, "")

	if _, err := r.Logs("pod"); err == nil {
		t.Fatal("no error without a namespace")
	}
	if _, err := r.Logs("pod", In("db")); err != nil || rec.namespace != "db" {
		t.Fatalf("namespace = %q, err = %v", rec.namespace, err)
	}
}
