package operatortest

import (
	"context"
	"testing"

	"github.com/capstan-operator/capstan/httpclient"
	"github.com/capstan-operator/capstan/httpclienttest"
	"github.com/capstan-operator/capstan/internal/fake"
	"github.com/capstan-operator/capstan/internal/scope"
)

type testApplication struct{ client *httpclient.Client }

func (a testApplication) HTTP() *httpclient.Client { return a.client }

type testClient struct{ ctx context.Context }

func (c testClient) Context() context.Context { return c.ctx }

// HTTP returns an HTTP client whose requests a fake answers, and that fake. A request with no stub fails with httpclient.ErrNotFaked.
func HTTP(t testing.TB) (*httpclient.Client, *httpclienttest.Fake) {
	client := httpclient.New(httpclient.Options{})
	ctx := scope.With(fake.WithTest(context.Background(), t), testApplication{client})

	return client, httpclienttest.New(testClient{ctx}).PreventStrayRequests()
}
