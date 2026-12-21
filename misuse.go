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
	report, reported := ctx.Value(misuseKey{}).(func(string))
	for _, misuse := range result.misuses {
		if reported {
			report(misuse)

			continue
		}
		if _, seen := r.misuseLogged.LoadOrStore(misuse, true); !seen {
			slog.WarnContext(ctx, misuse, "controller", r.gvkOf().Kind)
		}
	}
}
