package operatortest_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	admissionregistrationv1 "k8s.io/api/admissionregistration/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/operatortest"
	"github.com/capstan-operator/capstan/operatortest/internal/fixture"
)

func webhooksOf(bind func(*operator.Router)) operator.Options {
	return operator.Options{
		Resources:   fixture.Resources,
		Name:        "caches",
		Group:       fixture.GroupVersion.Group,
		Controllers: func(c *operator.Router, _ *operator.Config) { bind(c) },
	}
}

func TestAValidateHandlerRefusesTheObjectAndTheAPIServerSaysWhy(t *testing.T) {
	cluster := cachesWith(t, func(c *operator.Router) {
		c.Validate(func(_ *operator.Request, s, _ *fixture.Cache) error {
			if s.Spec.Replicas > 5 {
				return operator.Invalid("spec.replicas", "%d caches is too many", s.Spec.Replicas)
			}

			return nil
		})
	})

	cluster.AssertCreateRejected(cache(9), "spec.replicas: 9 caches is too many")
	cluster.Create(cache(2))
}

func TestEveryValidateHandlerRunsAndTheErrorsComeBackInOneMessage(t *testing.T) {
	cluster := cachesWith(t, func(c *operator.Router) {
		c.Validate(func(_ *operator.Request, _, _ *fixture.Cache) error {
			return operator.Invalid("spec.replicas", "first problem")
		})
		c.Validate(func(_ *operator.Request, _, _ *fixture.Cache) error { return errors.New("second problem") })
		c.Validate(func(_ *operator.Request, _, _ *fixture.Cache) error { return nil })
	})

	cluster.AssertCreateRejected(cache(1), "spec.replicas: first problem; second problem")
}

func TestAValidateHandlerSeesNoOldObjectOnCreateAndTheStoredOneOnUpdate(t *testing.T) {
	cluster := cachesWith(t, func(c *operator.Router) {
		c.Validate(func(_ *operator.Request, s, old *fixture.Cache) error {
			if old != nil && s.Spec.Replicas < old.Spec.Replicas {
				return operator.Invalid("spec.replicas", "cannot go down from %d", old.Spec.Replicas)
			}

			return nil
		})
	})
	cluster.Create(cache(3))

	cluster.AssertUpdateRejected[fixture.Cache]("sessions", "cannot go down from 3", func(s *fixture.Cache) { s.Spec.Replicas = 1 })
	cluster.Update[fixture.Cache]("sessions", func(s *fixture.Cache) { s.Spec.Replicas = 4 })
}

func TestMutateHandlersRunInTheOrderTheyWereAddedAndEachSeesTheChangesOfTheOneBefore(t *testing.T) {
	add := func(letter string) func(*operator.Request, *fixture.Cache) {
		return func(_ *operator.Request, s *fixture.Cache) {
			if s.Annotations == nil {
				s.Annotations = map[string]string{}
			}
			s.Annotations["order"] += letter
		}
	}
	cluster := cachesWith(t, func(c *operator.Router) {
		c.Mutate(add("a"))
		c.Mutate(add("b"))
		c.Mutate(add("c"))
	})

	cluster.Create(cache(1))

	if got := cluster.Get[fixture.Cache]("sessions").Annotations["order"]; got != "abc" {
		t.Fatalf("order = %q", got)
	}
}

func TestAMutateHandlerOnABuiltInKindChangesOnlyTheObjectsTheLabelSelects(t *testing.T) {
	cluster := cachesWith(t, func(c *operator.Router) {
		c.Mutate(func(_ *operator.Request, cm *corev1.ConfigMap) {
			if cm.Data == nil {
				cm.Data = map[string]string{}
			}
			cm.Data["injected"] = "yes"
		}).WhereLabel("inject", "true")
	})
	picked := notes("picked", nil)
	picked.Labels = map[string]string{"inject": "true"}

	cluster.Create(picked)
	cluster.Create(notes("left", nil))

	if got := cluster.Get[corev1.ConfigMap]("picked").Data["injected"]; got != "yes" {
		t.Fatalf("picked data = %v", cluster.Get[corev1.ConfigMap]("picked").Data)
	}
	if got := cluster.Get[corev1.ConfigMap]("left").Data; len(got) != 0 {
		t.Fatalf("left data = %v", got)
	}
}

func TestAHandlerOnABuiltInKindRunsOnlyInTheNamespacesTheLabelSelects(t *testing.T) {
	cluster := cachesWith(t, func(c *operator.Router) {
		c.Validate(func(_ *operator.Request, _, _ *corev1.ConfigMap) error {
			return operator.Invalid("data", "this namespace takes no notes")
		}).WhereNamespaceLabel("quiet", "true")
	})
	cluster.Create(notes("before", nil))

	cluster.Update[corev1.Namespace](cluster.Namespace(), func(ns *corev1.Namespace) { ns.Labels = map[string]string{"quiet": "true"} })

	cluster.AssertCreateRejected(notes("after", nil), "this namespace takes no notes")
}

func TestAValidateHandlerReadsTheClusterThroughTheRequest(t *testing.T) {
	cluster := cachesWith(t, func(c *operator.Router) {
		c.Validate(func(r *operator.Request, _, _ *fixture.Cache) error {
			if !r.Exists[corev1.ConfigMap]("allowed") {
				return operator.Invalid("metadata.name", "ConfigMap allowed does not exist")
			}

			return nil
		}).Reads[corev1.ConfigMap]()
	})

	cluster.AssertCreateRejected(cache(1), "ConfigMap allowed does not exist")
	cluster.Create(notes("allowed", nil))
	cluster.Create(cache(1))
}

func TestAValidateHandlerCannotReadAKindNoOneDeclared(t *testing.T) {
	cluster := cachesWith(t, func(c *operator.Router) {
		c.Validate(func(r *operator.Request, _, _ *fixture.Cache) error {
			r.Exists[corev1.ConfigMap]("allowed")

			return nil
		})
	})

	c := cluster.Client()
	err := c.Create(t.Context(), cache(1, func(s *fixture.Cache) { s.Namespace = cluster.Namespace() }))

	if err == nil || !strings.Contains(err.Error(), "is not declared on the webhook, add Reads") {
		t.Fatalf("err = %v", err)
	}
}

func TestAHandlerOnABuiltInKindWithNoWhereIsRefusedBeforeItCanRunOnTheWholeCluster(t *testing.T) {
	opts := webhooksOf(func(c *operator.Router) {
		c.Mutate(func(_ *operator.Request, _ *corev1.Pod) {})
	})

	_, _, err := operator.WebhookConfigurations(opts, "caches", "caches")

	if err == nil || !strings.Contains(err.Error(), "WhereLabel") {
		t.Fatalf("err = %v", err)
	}
}

func TestAMutateHandlerCanLeaveAnObjectAloneAndItIsStoredAsSent(t *testing.T) {
	cluster := cachesWith(t, func(c *operator.Router) {
		c.Mutate(func(_ *operator.Request, _ *fixture.Cache) {})
	})

	cluster.Create(cache(2))

	if got := cluster.Get[fixture.Cache]("sessions").Spec; got.Replicas != 2 || got.Storage.Size != "10Gi" {
		t.Fatalf("spec = %+v", got)
	}
}

func TestTheWebhooksOfAnOwnKindFailClosedAndThoseOfABuiltInKindFailOpenAndLeaveOutTheOperatorNamespace(t *testing.T) {
	opts := webhooksOf(func(c *operator.Router) {
		c.Validate(func(_ *operator.Request, _, _ *fixture.Cache) error { return nil })
		c.Mutate(func(_ *operator.Request, _ *corev1.Pod) {}).WhereLabel("inject", "true").WhereNamespaceLabel("team", "a")
	})

	validating, mutating, err := operator.WebhookConfigurations(opts, "caches-svc", "caches-system")
	if err != nil {
		t.Fatal(err)
	}

	own := validating.Webhooks[0]
	if *own.FailurePolicy != admissionregistrationv1.Fail || own.NamespaceSelector != nil || own.ObjectSelector != nil {
		t.Fatalf("own kind: policy %v, namespace selector %v, object selector %v", *own.FailurePolicy, own.NamespaceSelector, own.ObjectSelector)
	}
	if got := *own.ClientConfig.Service.Path; got != "/validate/cache.example.com/v1/cache" {
		t.Fatalf("own kind path = %s", got)
	}
	builtIn := mutating.Webhooks[0]
	wantNamespaces := &metav1.LabelSelector{
		MatchLabels:      map[string]string{"team": "a"},
		MatchExpressions: []metav1.LabelSelectorRequirement{{Key: "kubernetes.io/metadata.name", Operator: metav1.LabelSelectorOpNotIn, Values: []string{"caches-system"}}},
	}
	if *builtIn.FailurePolicy != admissionregistrationv1.Ignore ||
		!cmp.Equal(builtIn.NamespaceSelector, wantNamespaces) ||
		!cmp.Equal(builtIn.ObjectSelector.MatchLabels, map[string]string{"inject": "true"}) {
		t.Fatalf("built-in kind: policy %v, namespaces %v, objects %v", *builtIn.FailurePolicy, builtIn.NamespaceSelector, builtIn.ObjectSelector)
	}
	for _, wh := range []admissionregistrationv1.SideEffectClass{*own.SideEffects, *builtIn.SideEffects} {
		if wh != admissionregistrationv1.SideEffectClassNoneOnDryRun {
			t.Fatalf("side effects = %s", wh)
		}
	}
	if own.ClientConfig.Service.Name != "caches-svc" || own.ClientConfig.Service.Namespace != "caches-system" || *own.TimeoutSeconds == 0 {
		t.Fatalf("client config = %+v, timeout %d", own.ClientConfig.Service, *own.TimeoutSeconds)
	}
}

func TestTwoHandlersOfOneKindWithDifferentSelectorsGetTwoWebhooks(t *testing.T) {
	opts := webhooksOf(func(c *operator.Router) {
		c.Mutate(func(_ *operator.Request, _ *corev1.Pod) {}).WhereLabel("a", "1")
		c.Mutate(func(_ *operator.Request, _ *corev1.Pod) {}).WhereLabel("a", "1")
		c.Mutate(func(_ *operator.Request, _ *corev1.Pod) {}).WhereLabel("b", "2")
	})

	_, mutating, err := operator.WebhookConfigurations(opts, "caches", "caches")
	if err != nil {
		t.Fatal(err)
	}

	var paths []string
	for _, wh := range mutating.Webhooks {
		paths = append(paths, *wh.ClientConfig.Service.Path)
	}
	if want := []string{"/mutate/core/v1/pod", "/mutate/core/v1/pod-2"}; !cmp.Equal(paths, want) {
		t.Fatalf("paths = %v, want %v", paths, want)
	}
}

func TestBuildWritesWebhookFilesOnlyForTheKindsOfHandlersInUse(t *testing.T) {
	dir := inTempProject(t)
	opts := webhooksOf(func(c *operator.Router) {
		c.Validate(func(_ *operator.Request, _, _ *fixture.Cache) error { return nil })
	})

	operatortest.New(t, opts).Operator().Command("build", "--out=deploy", "--service=caches-svc", "--namespace=caches-system").AssertSuccess()

	if _, err := os.Stat(filepath.Join(dir, "deploy/webhooks/mutating.yaml")); !os.IsNotExist(err) {
		t.Fatalf("mutating.yaml: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "deploy/webhooks/validating.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"name: caches-svc", "namespace: caches-system", "failurePolicy: Fail"} {
		if !strings.Contains(string(data), want) {
			t.Errorf("validating.yaml lacks %q:\n%s", want, data)
		}
	}
}

func TestTheRoleOfAnOperatorWithWebhooksCanKeepItsCertificateSecretAndInjectTheCABundle(t *testing.T) {
	dir := inTempProject(t)
	opts := webhooksOf(func(c *operator.Router) {
		c.Validate(func(_ *operator.Request, _, _ *fixture.Cache) error { return nil })
	})

	operatortest.New(t, opts).Operator().Command("build", "--out=deploy", "--namespace=caches-system").AssertSuccess()

	data, err := os.ReadFile(filepath.Join(dir, "deploy/rbac/role.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"validatingwebhookconfigurations", "name: caches-webhooks", "secrets"} {
		if !strings.Contains(string(data), want) {
			t.Errorf("role.yaml lacks %q:\n%s", want, data)
		}
	}
}

func TestAboutTellsTheWebhookPortAndTheReplicasOnlyWhenTheOperatorServesWebhooks(t *testing.T) {
	with := operatortest.New(t, webhooksOf(func(c *operator.Router) {
		c.Validate(func(_ *operator.Request, _, _ *fixture.Cache) error { return nil })
	}))
	without := operatortest.New(t, cacheOptions())

	with.Operator().Command("about").AssertSuccess().AssertRow("Webhook port", "9443").AssertRow("Replicas", "2 or more")

	if out := without.Operator().Command("about").AssertSuccess(); strings.Contains(out.Stdout, "Webhook port") {
		t.Fatalf("stdout:\n%s", out.Stdout)
	}
}
