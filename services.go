package operator

import (
	"context"
	"fmt"
	"log/slog"
	"reflect"

	"github.com/capstan-operator/capstan/httpclient"
	"github.com/capstan-operator/capstan/internal/scope"
)

// App is the running application, as services.New sees it.
type App struct {
	opts Options
	app  *application
}

// Name is Options.Name.
func (a *App) Name() string { return a.opts.Name }

// Group is Options.Group.
func (a *App) Group() string { return a.opts.Group }

// Logger returns the default logger of the process.
func (a *App) Logger() *slog.Logger { return slog.Default() }

// HTTP returns the HTTP client of the application.
func (a *App) HTTP() *httpclient.Client { return a.app.HTTP() }

// BuildServices adapts a typed constructor for Options.Services.
// The application keeps a pointer to the value that build returns, or the pointer itself when S is a pointer type.
//
//	Services: operator.BuildServices(services.New),
func BuildServices[S any](build func(env *Env, app *App) S) func(env *Env, app *App) any {
	return func(env *Env, app *App) any {
		s := build(env, app)
		if reflect.TypeFor[S]().Kind() == reflect.Pointer {
			return s
		}

		return &s
	}
}

// ServicesOf returns the services of type T that Options.Services built, from a request, a command context or a test context.
// A T that is not a pointer finds the pointer to it and returns a copy.
// It panics when ctx carries no application or no services of type T.
//
//	func From(ctx context.Context) *Services { return operator.ServicesOf[*Services](ctx) }
func ServicesOf[T any](ctx context.Context) T {
	app := scope.Get[*application](ctx, "operator.ServicesOf")
	for _, s := range app.getServices() {
		if s == nil {
			continue
		}
		if found, ok := s.(T); ok {
			return found
		}
	}
	if typ := reflect.TypeFor[T](); typ.Kind() != reflect.Pointer {
		for _, s := range app.getServices() {
			if v := reflect.ValueOf(s); s != nil && v.Type() == reflect.PointerTo(typ) && !v.IsNil() {
				return v.Elem().Interface().(T)
			}
		}
	}
	panic(fmt.Sprintf("operator: the application has no services of type %s: build them with Options.Services", reflect.TypeFor[T]()))
}

// WithServices returns ctx whose application also carries services, for ServicesOf.
func WithServices(ctx context.Context, services ...any) context.Context {
	ctx = NewContext(ctx)
	scope.Get[*application](ctx, "operator.WithServices").addServices(services...)

	return ctx
}
