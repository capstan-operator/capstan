package operator

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/capstan-operator/capstan/httpclient"
)

const (
	redacted        = "[redacted]"
	minRedactLength = 4
)

type redactKey struct{}

type redactor struct {
	mu     sync.Mutex
	values []string
}

func withRedactor(ctx context.Context) context.Context {
	return context.WithValue(ctx, redactKey{}, &redactor{})
}

func redactorOf(ctx context.Context) *redactor {
	if ctx == nil {
		return nil
	}
	red, _ := ctx.Value(redactKey{}).(*redactor)

	return red
}

// Redact makes the rest of the run replace each value with [redacted] in conditions, events and logs.
// Use it for a secret that came from somewhere other than a Secret object. Values shorter than 4 characters are left alone.
// It panics when ctx is not the request of a reconcile.
func Redact(ctx context.Context, values ...string) {
	red := redactorOf(ctx)
	if red == nil {
		panic("operator.Redact needs the request of a reconcile, ctx does not carry one")
	}
	red.add(values...)
}

func (red *redactor) add(values ...string) {
	if red == nil {
		return
	}
	red.mu.Lock()
	defer red.mu.Unlock()
	for _, v := range values {
		if len(v) >= minRedactLength && !slices.Contains(red.values, v) {
			red.values = append(red.values, v)
		}
	}
}

func (red *redactor) noteObjects(objs ...client.Object) {
	if red == nil {
		return
	}
	for _, obj := range objs {
		secret, ok := secretOf(obj)
		if !ok {
			continue
		}
		for _, v := range secret.Data {
			red.add(string(v))
		}
		for _, v := range secret.StringData {
			red.add(v)
		}
	}
}

func (red *redactor) apply(text string) string {
	if red == nil {
		return text
	}
	red.mu.Lock()
	values := slices.Clone(red.values)
	red.mu.Unlock()
	slices.SortFunc(values, func(a, b string) int { return len(b) - len(a) })
	for _, v := range values {
		text = strings.ReplaceAll(text, v, redacted)
	}

	return text
}

type redactedError struct {
	err error
	msg string
}

func (e *redactedError) Error() string { return e.msg }

func (e *redactedError) Unwrap() error { return e.err }

func (red *redactor) error(err error) error {
	if err == nil || red == nil {
		return err
	}

	return &redactedError{err: err, msg: red.apply(plain(err))}
}

// plain is err.Error() with the body of an HTTP client error left out.
func plain(err error) string {
	msg := err.Error()
	if status, ok := errors.AsType[*httpclient.StatusError](err); ok {
		msg = strings.Replace(msg, status.Error(), statusLine(status), 1)
	}
	if decode, ok := errors.AsType[*httpclient.DecodeError](err); ok {
		msg = strings.Replace(msg, decode.Error(), fmt.Sprintf("the response from %s (%d) can't be decoded", decode.URL, decode.Status), 1)
	}

	return msg
}

func statusLine(e *httpclient.StatusError) string {
	full := e.Error()
	marker := fmt.Sprintf(" returned %d %s", e.Response.Status, http.StatusText(e.Response.Status))
	if i := strings.Index(full, marker); i >= 0 {
		full = full[:i+len(marker)]
	}

	return strings.TrimPrefix(full, "httpclient: ")
}

type plainError struct{ err error }

func (e plainError) Error() string { return plain(e.err) }

func (e plainError) Unwrap() error { return e.err }

func plainArgs(args []any) []any {
	out := make([]any, len(args))
	for i, a := range args {
		if err, ok := a.(error); ok {
			a = plainError{err}
		}
		out[i] = a
	}

	return out
}

func sprintf(format string, args ...any) string {
	return fmt.Sprintf(format, plainArgs(args)...)
}

func secretOf(obj client.Object) (*corev1.Secret, bool) {
	switch o := obj.(type) {
	case *corev1.Secret:
		return o, o != nil
	case *unstructured.Unstructured:
		if o == nil || o.GetKind() != "Secret" || o.GroupVersionKind().Group != "" {
			return nil, false
		}
		secret := &corev1.Secret{}
		if err := runtime.DefaultUnstructuredConverter.FromUnstructured(o.Object, secret); err != nil {
			return nil, false
		}

		return secret, true
	}

	return nil, false
}
