package operator

import (
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
)

func configMaps(*Request, *corev1.ConfigMap) *Result { return Apply() }

func secrets(*Request, *corev1.Secret) *Result { return Apply() }

func TestAGroupGivesItsControllersTheConcurrencyOfTheRouterItWasCalledOn(t *testing.T) {
	c := newRouter(&Config{})

	c.Concurrency(4).Group(func(c *Router) {
		c.Reconcile(configMaps)
		c.Reconcile(secrets).Concurrency(1)
	})
	c.Reconcile(func(*Request, *corev1.Service) *Result { return Apply() })

	got := *c.bindings
	if got[0].concurrency != 4 || got[1].concurrency != 1 || got[2].concurrency != 0 {
		t.Fatalf("concurrency = %d, %d, %d", got[0].concurrency, got[1].concurrency, got[2].concurrency)
	}
}

func TestTheConfigGivesTheDefaultConcurrency(t *testing.T) {
	c := newRouter(&Config{Controllers: ControllersConfig{Concurrency: 3}})

	c.Reconcile(configMaps)

	if got := (*c.bindings)[0].concurrency; got != 3 {
		t.Fatalf("concurrency = %d", got)
	}
}

func TestEveryKeepsTheDelayOfTheController(t *testing.T) {
	c := newRouter(&Config{})

	c.Reconcile(configMaps).Every(time.Minute)

	if got := (*c.bindings)[0].every; got != time.Minute {
		t.Fatalf("every = %s", got)
	}
}

func TestFinalizeRefusesAHandlerOfAnotherKind(t *testing.T) {
	c := newRouter(&Config{})
	b := c.Reconcile(configMaps)

	defer func() {
		got, _ := recover().(string)
		if !strings.Contains(got, "Finalize takes *v1.Secret, the controller reconciles *v1.ConfigMap") {
			t.Fatalf("panic = %q", got)
		}
	}()
	b.Finalize(secrets)
}

func TestTheSubjectOfAControllerIsTheKindOfItsHandler(t *testing.T) {
	c := newRouter(&Config{})

	b := c.Reconcile(configMaps)

	if got := b.Subject().Name(); got != "ConfigMap" {
		t.Fatalf("subject = %s", got)
	}
}
