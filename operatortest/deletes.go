package operatortest

import (
	"context"
	"fmt"
	"strings"

	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"

	eventsv1 "k8s.io/api/events/v1"

	"github.com/capstan-operator/capstan"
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

func (c *Cluster) deleteWith(obj client.Object, name string, with []DeleteOption) error {
	c.t.Helper()
	c.boot()
	var s deleteSettings
	for _, apply := range with {
		apply(&s)
	}
	key := c.keyOf(obj, name)
	obj.SetName(key.Name)
	obj.SetNamespace(key.Namespace)

	api := c.client
	if s.user != "" {
		cfg := rest.CopyConfig(c.config)
		cfg.Impersonate = rest.ImpersonationConfig{UserName: s.user, Groups: append([]string{"system:masters"}, s.groups...)}
		impersonated, err := client.New(cfg, client.Options{Scheme: operator.Scheme()})
		if err != nil {
			c.t.Fatalf("API client as %s: %v", s.user, err)
		}
		api = impersonated
	}
	var opts []client.DeleteOption
	if s.dryRun {
		opts = append(opts, client.DryRunAll)
	}

	return api.Delete(c.t.Context(), obj, opts...)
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

// AssertEventMessage fails the test unless an event of that type and reason with a message containing text was recorded for name, polling until it appears.
func (c *Cluster) AssertEventMessage(name string, kind operator.EventType, reason, text string) {
	c.t.Helper()
	c.boot()
	want := fmt.Sprintf("event %s/%s for %q containing %q", kind, reason, name, text)
	c.eventually(want, func(ctx context.Context) (bool, string) {
		var list eventsv1.EventList
		if err := c.client.List(ctx, &list, client.InNamespace(c.namespace)); err != nil {
			return false, err.Error()
		}
		var seen []string
		for _, ev := range list.Items {
			if ev.Regarding.Name == name && ev.Type == string(kind) && ev.Reason == reason && strings.Contains(ev.Note, text) {
				return true, ""
			}
			seen = append(seen, fmt.Sprintf("%s %s/%s %q", ev.Regarding.Name, ev.Type, ev.Reason, ev.Note))
		}
		if len(seen) == 0 {
			return false, "no events"
		}

		return false, strings.Join(seen, ", ")
	})
}
