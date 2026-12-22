package operator

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

var devHealthFile = filepath.Join("bin", "dev", "health")

type explainSource interface {
	Describe() string
	Subjects(ctx context.Context, kind explainKind) (SubjectList, error)
	Explain(ctx context.Context, kind explainKind, namespace, name string) (Explanation, error)
	Close()
}

type notLeaderError struct{ leader string }

func (e *notLeaderError) Error() string {
	if e.leader == "" {
		return "this operator is not the leader, and the leader is unknown"
	}

	return fmt.Sprintf("this operator is not the leader, the leader is %s", e.leader)
}

type explainClient struct {
	base string
	http *http.Client
}

func newExplainClient(base string) *explainClient {
	return &explainClient{base: base, http: &http.Client{Timeout: 10 * time.Second}}
}

func (e *explainClient) get(ctx context.Context, path string, query url.Values, into any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, e.base+path+"?"+query.Encode(), nil)
	if err != nil {
		return err
	}
	resp, err := e.http.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode == http.StatusOK {
		return json.Unmarshal(body, into)
	}
	var failure ExplainError
	if json.Unmarshal(body, &failure) != nil || failure.Error == "" {
		return fmt.Errorf("the operator answered %s", resp.Status)
	}
	if failure.Error == errNotLeader {
		return &notLeaderError{leader: failure.Leader}
	}

	return errors.New(failure.Error)
}

func (e *explainClient) subjects(ctx context.Context, kind explainKind) (SubjectList, error) {
	var list SubjectList
	err := e.get(ctx, subjectsPath, url.Values{"kind": {kind.Kind}, "group": {kind.Group}}, &list)

	return list, err
}

func (e *explainClient) explain(ctx context.Context, kind explainKind, namespace, name string) (Explanation, error) {
	var found Explanation
	err := e.get(ctx, explainPath, url.Values{"kind": {kind.Kind}, "group": {kind.Group}, "namespace": {namespace}, "name": {name}}, &found)

	return found, err
}

type devSource struct {
	port   int
	label  string
	client *explainClient
}

func (d *devSource) Describe() string {
	return fmt.Sprintf("%s, on localhost:%d", d.label, d.port)
}

func (d *devSource) Subjects(ctx context.Context, kind explainKind) (SubjectList, error) {
	return d.client.subjects(ctx, kind)
}

func (d *devSource) Explain(ctx context.Context, kind explainKind, namespace, name string) (Explanation, error) {
	return d.client.explain(ctx, kind, namespace, name)
}

func (d *devSource) Close() {}

func openDevSource(ctx context.Context, dir string) (*devSource, error) {
	data, err := os.ReadFile(filepath.Join(dir, devHealthFile))
	if err != nil {
		return nil, err
	}
	port, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || port <= 0 || port > 65535 {
		return nil, fmt.Errorf("%s does not hold a port", devHealthFile)
	}
	return probeLocalSource(ctx, port, "the local operator of the dev command")
}

func probeLocalSource(ctx context.Context, port int, label string) (*devSource, error) {
	source := &devSource{port: port, label: label, client: newExplainClient("http://127.0.0.1:" + strconv.Itoa(port))}
	probe, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(probe, http.MethodGet, source.client.base+subjectsPath, nil)
	if err != nil {
		return nil, err
	}
	resp, err := source.client.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("nothing answers on localhost:%d, the operator is not running", port)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusOK || answersNotLeader(resp) {
		return source, nil
	}

	return nil, fmt.Errorf("localhost:%d answered %s, it is not the operator", port, resp.Status)
}

func answersNotLeader(resp *http.Response) bool {
	if resp.StatusCode != http.StatusServiceUnavailable {
		return false
	}
	var reply ExplainError

	return json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&reply) == nil && reply.Error == errNotLeader
}
