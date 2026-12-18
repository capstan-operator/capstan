package operator

import (
	"context"
	"log/slog"
)

type misuseKey struct{}

// WithMisuseReporter returns ctx for a test run that hands each misuse of a Result to report instead of logging it.
func WithMisuseReporter(ctx context.Context, report func(string)) context.Context {
	return context.WithValue(ctx, misuseKey{}, report)
}

func (r *reconciler) reportMisuse(ctx context.Context, result *Result) {
	if result.misuse == "" {
		return
	}
	if report, ok := ctx.Value(misuseKey{}).(func(string)); ok {
		report(result.misuse)

		return
	}
	r.misuseOnce.Do(func() { slog.WarnContext(ctx, result.misuse, "controller", r.gvkOf().Kind) })
}
