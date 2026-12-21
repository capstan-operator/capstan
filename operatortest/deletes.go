package operatortest

import (
	"fmt"

	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// DeleteOption changes how Delete and AssertDeleteRejected send the delete.
type DeleteOption func(*deleteSettings)

type deleteSettings struct {
	user   string
	groups []string
	dryRun bool
}

// By sends the delete as the user, with the groups, so a webhook sees them in Request.User.
// The user also belongs to system:masters, so the API server lets the delete through its own authorization.
func By(user string, groups ...string) DeleteOption {
	return func(s *deleteSettings) { s.user, s.groups = user, groups }
}

// DryRun sends the delete as a dry run, which the API server does not store.
func DryRun() DeleteOption {
	return func(s *deleteSettings) { s.dryRun = true }
}

func (tg *target) deleteWith(obj client.Object, name string, with []DeleteOption) error {
	tg.t.Helper()
	tg.cluster.boot()
	var s deleteSettings
	for _, apply := range with {
		apply(&s)
	}
	key := tg.keyOf(obj, name)
	obj.SetName(key.Name)
	obj.SetNamespace(key.Namespace)

	api := tg.client
	if s.user != "" {
		cfg := rest.CopyConfig(tg.config)
		cfg.Impersonate = rest.ImpersonationConfig{UserName: s.user, Groups: append([]string{"system:masters"}, s.groups...)}
		impersonated, err := client.New(cfg, client.Options{Scheme: tg.cluster.opts.Scheme()})
		if err != nil {
			tg.t.Fatalf("API client as %s: %v", s.user, err)
		}
		api = impersonated
	}
	var opts []client.DeleteOption
	if s.dryRun {
		opts = append(opts, client.DryRunAll)
	}

	return api.Delete(tg.t.Context(), obj, opts...)
}

// AssertDeleteRejected fails the test unless the API server refuses to delete the object of kind T with an error containing text.
func (c *Cluster) AssertDeleteRejected[T any, PT interface {
	*T
	client.Object
}](name, text string, with ...DeleteOption) {
	c.t.Helper()
	c.Get[T, PT](name)
	c.assertRejected(fmt.Sprintf("delete %T %s", new(T), name), c.deleteWith(PT(new(T)), name, with), text)
}
