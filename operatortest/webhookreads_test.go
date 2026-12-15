package operatortest_test

import (
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/operatortest/internal/fixture"
)

func requireTheme(r *operator.Request, _, _ *fixture.Cache) error {
	theme, err := r.GetKind(configMapKind, "theme")
	if err != nil {
		return err
	}
	if theme == nil {
		return operator.Invalid("metadata.name", "ConfigMap theme does not exist")
	}

	return nil
}

func countTaggedInWebhook(r *operator.Request, _, _ *fixture.Cache) error {
	items, err := r.ListKind(configMapKind, map[string]string{"tier": "web"})
	if err != nil {
		return err
	}

	return operator.Invalid("spec.replicas", "%d tagged", len(items))
}

func tailInWebhook(r *operator.Request, _, _ *fixture.Cache) error {
	out, err := r.Logs("sessions-0")
	if err != nil {
		return err
	}

	return operator.Invalid("spec.replicas", "last line %s", strings.TrimSpace(out))
}

func TestAValidateHandlerReadsAKindWithoutAGoTypeWhenItDeclaresReadsKind(t *testing.T) {
	cluster := cachesWith(t, func(c *operator.Router) {
		c.Validate(requireTheme).ReadsKind(configMapKind)
	})

	cluster.AssertCreateRejected(cache(1), "ConfigMap theme does not exist")
	cluster.Create(settingsMap("theme", "dark"))
	cluster.Create(cache(1))
}

func TestAValidateHandlerListsAKindWithoutAGoTypeAndHonoursTheSelector(t *testing.T) {
	cluster := cachesWith(t, func(c *operator.Router) {
		c.Validate(countTaggedInWebhook).ReadsKind(configMapKind)
	})
	cluster.Create(settingsMap("theme", "dark"))
	cluster.Create(notes("plain", nil))

	cluster.AssertCreateRejected(cache(1), "spec.replicas: 1 tagged")
}

func TestAMutateHandlerReadsAKindWithoutAGoTypeWhenItDeclaresReadsKind(t *testing.T) {
	cluster := cachesWith(t, func(c *operator.Router) {
		c.Mutate(func(r *operator.Request, s *fixture.Cache) {
			theme, err := r.GetKind(configMapKind, "theme")
			if err != nil || theme == nil {
				return
			}
			color, _, _ := unstructured.NestedString(theme.Object, "data", "color")
			s.Annotations = map[string]string{"color": color}
		}).ReadsKind(configMapKind)
	})
	cluster.Create(settingsMap("theme", "dark"))

	cluster.Create(cache(1))

	if got := cluster.Get[fixture.Cache]("sessions").Annotations["color"]; got != "dark" {
		t.Fatalf("color = %q", got)
	}
}

func TestAValidateHandlerReadsAnyKindWhenItDeclaresReadsAllKinds(t *testing.T) {
	cluster := cachesWith(t, func(c *operator.Router) {
		c.Validate(requireTheme).ReadsAllKinds()
	})

	cluster.AssertCreateRejected(cache(1), "ConfigMap theme does not exist")
	cluster.Create(settingsMap("theme", "dark"))
	cluster.Create(cache(1))
}

func TestAKindDeclaredByAControllerIsReadInAWebhookToo(t *testing.T) {
	cluster := cachesWith(t, func(c *operator.Router) {
		c.Reconcile(fixture.Reconcile).WatchesKind(configMapKind)
		c.Validate(requireTheme)
	})

	cluster.AssertCreateRejected(cache(1), "ConfigMap theme does not exist")
	cluster.Create(settingsMap("theme", "dark"))
	cluster.Create(cache(1))
}

func TestAValidateHandlerCannotReadAKindNoOneDeclaredWithGetKindOrListKind(t *testing.T) {
	for name, handler := range map[string]func(*operator.Request, *fixture.Cache, *fixture.Cache) error{
		"GetKind":  requireTheme,
		"ListKind": countTaggedInWebhook,
	} {
		t.Run(name, func(t *testing.T) {
			cluster := cachesWith(t, func(c *operator.Router) { c.Validate(handler) })

			err := cluster.Client().Create(t.Context(), cache(1, func(s *fixture.Cache) { s.Namespace = cluster.Namespace() }))

			if err == nil || !strings.Contains(err.Error(), "is not declared on the webhook, add ReadsKind or ReadsAllKinds") {
				t.Fatalf("err = %v", err)
			}
		})
	}
}

func TestAValidateHandlerReadsPodLogsWhenItDeclaresReadsLogs(t *testing.T) {
	cluster := cachesWith(t, func(c *operator.Router) { c.Validate(tailInWebhook).ReadsLogs() })
	cluster.Pod("sessions-0").Logs("panic: out of memory\n")

	cluster.AssertCreateRejected(cache(1), "last line panic: out of memory")
}

func TestAMutateHandlerReadsPodLogsWhenItDeclaresReadsLogs(t *testing.T) {
	cluster := cachesWith(t, func(c *operator.Router) {
		c.Mutate(func(r *operator.Request, s *fixture.Cache) {
			out, err := r.Logs("sessions-0")
			if err == nil {
				s.Annotations = map[string]string{"last": strings.TrimSpace(out)}
			}
		}).ReadsLogs()
	})
	cluster.Pod("sessions-0").Logs("ready\n")

	cluster.Create(cache(1))

	if got := cluster.Get[fixture.Cache]("sessions").Annotations["last"]; got != "ready" {
		t.Fatalf("last = %q", got)
	}
}

func TestAValidateHandlerCannotReadLogsWithoutReadsLogs(t *testing.T) {
	cluster := cachesWith(t, func(c *operator.Router) { c.Validate(tailInWebhook) })
	cluster.Pod("sessions-0").Logs("anything")

	err := cluster.Client().Create(t.Context(), cache(1, func(s *fixture.Cache) { s.Namespace = cluster.Namespace() }))

	if err == nil || !strings.Contains(err.Error(), "Logs needs ReadsLogs() on the webhook") {
		t.Fatalf("err = %v", err)
	}
}

func TestASecretReadByKindInAWebhookIsHiddenInTheRefusal(t *testing.T) {
	cluster := cachesWith(t, func(c *operator.Router) {
		c.Validate(func(r *operator.Request, _, _ *fixture.Cache) error {
			creds, err := r.GetKind(corev1.SchemeGroupVersion.WithKind("Secret"), "creds")
			if err != nil {
				return fmt.Errorf("no creds: %w", err)
			}
			if creds == nil {
				return errors.New("no creds: <nil>")
			}
			encoded, _, _ := unstructured.NestedString(creds.Object, "data", "token")
			token, _ := base64.StdEncoding.DecodeString(encoded)

			return fmt.Errorf("login with %s failed", token)
		}).ReadsKind(corev1.SchemeGroupVersion.WithKind("Secret"))
	})
	cluster.Create(secret("creds", "s3cret-token"))

	err := cluster.Client().Create(t.Context(), cache(1, func(s *fixture.Cache) { s.Namespace = cluster.Namespace() }))

	if err == nil || strings.Contains(err.Error(), "s3cret-token") || !strings.Contains(err.Error(), "[redacted]") {
		t.Fatalf("err = %v", err)
	}
}
