package operatortest

import (
	"context"
	"fmt"
	"strings"

	eventsv1 "k8s.io/api/events/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/capstan-operator/capstan"
)

// AssertEvent fails the test unless an event of that type and reason was recorded for name, polling until it appears.
func (c *Cluster) AssertEvent(name string, kind operator.EventType, reason string) {
	c.t.Helper()
	c.AssertEventMessage(name, kind, reason, "")
}

// AssertEventMessage fails the test unless an event of that type and reason with a message containing text was recorded for name, polling until it appears.
func (c *Cluster) AssertEventMessage(name string, kind operator.EventType, reason, text string) {
	c.t.Helper()
	c.boot()
	want := fmt.Sprintf("event %s/%s for %q", kind, reason, name)
	if text != "" {
		want += fmt.Sprintf(" containing %q", text)
	}
	c.eventually(want, func(ctx context.Context) (bool, string) {
		events, err := c.eventsAbout(ctx)
		if err != nil {
			return false, err.Error()
		}
		var seen []string
		for _, ev := range events {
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

func (c *Cluster) eventsAbout(ctx context.Context) ([]eventsv1.Event, error) {
	var events []eventsv1.Event
	for _, namespace := range []string{c.namespace, metav1.NamespaceDefault} {
		var list eventsv1.EventList
		if err := c.client.List(ctx, &list, client.InNamespace(namespace)); err != nil {
			return nil, err
		}
		for _, ev := range list.Items {
			if namespace == c.namespace || !ev.CreationTimestamp.Before(&c.bootedAt) {
				events = append(events, ev)
			}
		}
	}

	return events, nil
}
