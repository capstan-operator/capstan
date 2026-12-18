package operator

import (
	"context"
	"fmt"

	"github.com/capstan-operator/capstan/internal/otel"
	"github.com/capstan-operator/capstan/internal/scope"
)

func flushTracing(ctx context.Context) {
	if app, ok := scope.Find[*application](ctx); ok {
		_ = app.tracing.Shutdown(ctx)
	}
}

type localKey struct{}

// Local returns ctx for a run on a developer machine or in a test: leader election, the metrics and health servers and the webhook server are off, unless WithWebhookListener gives a listener.
func Local(ctx context.Context) context.Context {
	return context.WithValue(ctx, localKey{}, true)
}

func isLocal(ctx context.Context) bool {
	local, _ := ctx.Value(localKey{}).(bool)

	return local
}

// Boot reads the environment, builds the services of opts and starts the logs.
// It does nothing when ctx already carries a booted application. A bad variable stops it with every problem found.
func Boot(ctx context.Context, opts Options) (context.Context, error) {
	ctx = withApplication(ctx)
	app := scope.Get[*application](ctx, "operator.Boot")

	app.bootMu.Lock()
	defer app.bootMu.Unlock()
	if app.booted {
		return ctx, nil
	}

	if err := checkResources(opts); err != nil {
		return ctx, err
	}
	kinds, err := newKindSet(opts.Resources, opts.Requires, opts.Conversions)
	if err != nil {
		return ctx, fmt.Errorf("Options: %w", err)
	}

	env := ReadEnv()
	cfg := newConfig(opts, env)
	var built []any
	if opts.Services != nil {
		built = append(built, opts.Services(env, &App{opts: opts, app: app}))
	}
	if err := env.Err(); err != nil {
		return ctx, fmt.Errorf("bad environment: %w", err)
	}

	installLogging(cfg.Log.Level)
	tracing, err := otel.Install(ctx, otel.Config{Name: opts.Name})
	if err != nil {
		return ctx, fmt.Errorf("tracing: %w", err)
	}
	app.tracing = tracing
	app.mu.Lock()
	app.kinds = kinds
	app.mu.Unlock()
	ctx = otel.Ensure(ctx)
	app.addServices(built...)
	app.booted = true

	return ctx, nil
}
