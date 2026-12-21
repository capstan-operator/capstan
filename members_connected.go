package operator

import "context"

type memberConnectedKey struct{}

// WithMemberConnected returns ctx for a test run that tells report each time a member connection built from a Secret version starts serving.
func WithMemberConnected(ctx context.Context, report func(member, secretVersion string)) context.Context {
	return context.WithValue(ctx, memberConnectedKey{}, report)
}

func (r *memberRegistry) noteConnected(m *member) {
	if report, ok := r.ctx.Value(memberConnectedKey{}).(func(string, string)); ok {
		report(m.name, m.version)
	}
}
