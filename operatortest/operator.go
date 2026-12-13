package operatortest

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"

	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/apiutil"

	"github.com/capstan-operator/capstan"
)

// Operator is the operator under test: its commands, its metrics and its context.
type Operator struct {
	cluster *Cluster
}

// Operator returns the operator that runs in this cluster.
func (c *Cluster) Operator() *Operator { return &Operator{cluster: c} }

// Context returns the application context of the operator.
func (o *Operator) Context() context.Context { return o.cluster.appCtx }

// Command runs the named command with captured output.
func (o *Operator) Command(name string, args ...string) *Output {
	c := o.cluster
	c.t.Helper()
	var stdout, stderr bytes.Buffer
	code := operator.Execute(
		c.appCtx,
		c.opts,
		append([]string{name}, args...),
		strings.NewReader(""),
		&stdout,
		&stderr,
	)

	return &Output{t: c.t, Code: code, Stdout: stdout.String(), Stderr: stderr.String()}
}

// Explain returns what the explain endpoint says about the object of kind T, once the operator has reconciled it.
func (o *Operator) Explain[T any, PT interface {
	*T
	client.Object
}](name string) operator.Explanation {
	c := o.cluster
	c.t.Helper()
	c.boot()
	var found operator.Explanation
	c.eventually(fmt.Sprintf("%T %q to have a trace", new(T), name), func(context.Context) (bool, string) {
		got, err := o.fetchExplanation(PT(new(T)), name)
		if err != nil || len(got.Traces) == 0 {
			return false, fmt.Sprint(err)
		}
		found = got

		return true, ""
	})

	return found
}

// AssertTrace fails the test unless one of the kept traces of the object of kind T satisfies check, polling until one does.
// It returns the newest trace that does.
func (o *Operator) AssertTrace[T any, PT interface {
	*T
	client.Object
}](name, what string, check func(operator.Trace) bool) operator.Trace {
	c := o.cluster
	c.t.Helper()
	c.boot()
	var match operator.Trace
	c.eventually(fmt.Sprintf("%T %q to have %s in its traces", new(T), name, what), func(context.Context) (bool, string) {
		got, err := o.fetchExplanation(PT(new(T)), name)
		if err != nil {
			return false, err.Error()
		}
		for _, tr := range got.Traces {
			if check(tr) {
				match = tr

				return true, ""
			}
		}

		return false, fmt.Sprintf("%d traces, none matches", len(got.Traces))
	})

	return match
}

func (o *Operator) fetchExplanation(obj client.Object, name string) (operator.Explanation, error) {
	c := o.cluster
	gvk, err := apiutil.GVKForObject(obj, operator.Scheme())
	if err != nil {
		return operator.Explanation{}, err
	}
	key := c.keyOf(obj, name)
	query := url.Values{"kind": {gvk.Kind}, "group": {gvk.Group}, "namespace": {key.Namespace}, "name": {name}}
	rec := httptest.NewRecorder()
	operator.ExplainHandler(c.appCtx).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/debug/explain?"+query.Encode(), nil))
	if rec.Code != http.StatusOK {
		return operator.Explanation{}, fmt.Errorf("explain answered %d: %s", rec.Code, strings.TrimSpace(rec.Body.String()))
	}
	var found operator.Explanation
	if err := json.Unmarshal(rec.Body.Bytes(), &found); err != nil {
		return operator.Explanation{}, err
	}

	return found, nil
}
