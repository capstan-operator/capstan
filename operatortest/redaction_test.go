package operatortest_test

import (
	"context"
	"testing"

	corev1 "k8s.io/api/core/v1"
	eventsv1 "k8s.io/api/events/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/operatortest"
	"github.com/capstan-operator/capstan/operatortest/internal/fixture"
)

func eventNote(t *testing.T, cluster *operatortest.Cluster, reason string) string {
	t.Helper()
	var note string
	cluster.AssertThat[fixture.Cache]("sessions", "the "+reason+" event", func(*fixture.Cache) bool {
		var list eventsv1.EventList
		if err := cluster.Client().List(context.Background(), &list, client.InNamespace(cluster.Namespace())); err != nil {
			return false
		}
		for _, ev := range list.Items {
			if ev.Reason == reason {
				note = ev.Note

				return true
			}
		}

		return false
	})

	return note
}

func TestASecretValueTheRunReadIsHiddenInTheConditionAndTheEvent(t *testing.T) {
	handler := func(r *operator.Request, cache *fixture.Cache) *operator.Result {
		creds, err := r.Require[corev1.Secret]("creds")
		if err != nil {
			return operator.Fail(err)
		}
		token := string(creds.Data["token"])

		return operator.NotReady("LoginFailed", "login with %s failed", token).Event(operator.Warning, "LoginFailed", "token %s rejected", token)
	}
	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(handler).Reads[corev1.Secret]() })
	cluster.Create(secret("creds", "s3cret-token"))

	cluster.Create(cache(1))

	cluster.AssertThat[fixture.Cache]("sessions", "a redacted message", func(s *fixture.Cache) bool {
		cond := findReady(s)

		return cond != nil && cond.Message == "login with [redacted] failed"
	})
	if note := eventNote(t, cluster, "LoginFailed"); note != "token [redacted] rejected" {
		t.Fatalf("event note = %q", note)
	}
}

func TestASecretValueTheRunListedIsHiddenInTheCondition(t *testing.T) {
	handler := func(r *operator.Request, cache *fixture.Cache) *operator.Result {
		secrets, err := r.List[corev1.Secret](map[string]string{"app": "sessions"})
		if err != nil || len(secrets) == 0 {
			return operator.NotReady("NoSecret", "no secret")
		}

		return operator.NotReady("Listed", "found %s", secrets[0].Data["token"])
	}
	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(handler).Reads[corev1.Secret]() })
	creds := secret("listed", "listed-token")
	creds.Labels = map[string]string{"app": "sessions"}
	cluster.Create(creds)

	cluster.Create(cache(1))

	cluster.AssertCondition[fixture.Cache]("sessions", "Ready", metav1.ConditionFalse, "Listed")
	cluster.AssertThat[fixture.Cache]("sessions", "a redacted message", func(s *fixture.Cache) bool { return findReady(s).Message == "found [redacted]" })
}

func TestASecretValueTheRunWroteIsHiddenInTheCondition(t *testing.T) {
	handler := func(r *operator.Request, cache *fixture.Cache) *operator.Result {
		password := "generated-password"

		return operator.Apply(&corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: "db"},
			StringData: map[string]string{"password": password},
		}).NotReady("Pending", "password is %s", password)
	}
	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(handler).Owns[corev1.Secret]() })

	cluster.Create(cache(1))

	cluster.AssertThat[fixture.Cache]("sessions", "a redacted message", func(s *fixture.Cache) bool {
		cond := findReady(s)

		return cond != nil && cond.Message == "password is [redacted]"
	})
}

func TestAValueGivenToRedactIsHiddenInTheCondition(t *testing.T) {
	handler := func(r *operator.Request, cache *fixture.Cache) *operator.Result {
		operator.Redact(r, "sdk-issued-token", "abc")

		return operator.NotReady("Issued", "token sdk-issued-token abc")
	}
	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(handler) })

	cluster.Create(cache(1))

	cluster.AssertThat[fixture.Cache]("sessions", "a redacted message", func(s *fixture.Cache) bool {
		cond := findReady(s)

		return cond != nil && cond.Message == "token [redacted] abc"
	})
}

func TestAValueUnderFourCharactersIsLeftAloneInTheCondition(t *testing.T) {
	handler := func(r *operator.Request, cache *fixture.Cache) *operator.Result {
		creds, err := r.Require[corev1.Secret]("pin")
		if err != nil {
			return operator.Fail(err)
		}

		return operator.NotReady("Pin", "pin is %s", creds.Data["token"])
	}
	cluster := cachesWith(t, func(c *operator.Router) { c.Reconcile(handler).Reads[corev1.Secret]() })
	cluster.Create(secret("pin", "123"))

	cluster.Create(cache(1))

	cluster.AssertThat[fixture.Cache]("sessions", "the short value", func(s *fixture.Cache) bool {
		cond := findReady(s)

		return cond != nil && cond.Message == "pin is 123"
	})
}

func findReady(s *fixture.Cache) *metav1.Condition {
	for i := range s.Status.Conditions {
		if s.Status.Conditions[i].Type == "Ready" {
			return &s.Status.Conditions[i]
		}
	}

	return nil
}
