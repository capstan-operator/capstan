package operatortest_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/capstan-operator/capstan"
	"github.com/capstan-operator/capstan/operatortest"
	"github.com/capstan-operator/capstan/operatortest/internal/fixture"
)

func rulesOf(t *testing.T, bind func(*operator.Binding) *operator.Binding) []rbacv1.PolicyRule {
	t.Helper()
	rules, err := operator.Rules(operator.Options{Resources: fixture.Resources, Name: "caches", Controllers: func(c *operator.Router, _ *operator.Config) {
		bind(c.Reconcile(func(*operator.Request, *fixture.Cache) *operator.Result { return nil }))
	}})
	if err != nil {
		t.Fatal(err)
	}

	return rules
}

func ruleFor(rules []rbacv1.PolicyRule, group, resource string) *rbacv1.PolicyRule {
	for i, r := range rules {
		if r.APIGroups[0] == group && len(r.Resources) == 1 && r.Resources[0] == resource {
			return &rules[i]
		}
	}

	return nil
}

func TestReadsKindGrantsReadVerbsOnTheResourceOfEachKind(t *testing.T) {
	issuer := schema.GroupVersionKind{Group: "cert-manager.io", Version: "v1", Kind: "Issuer"}

	rules := rulesOf(t, func(b *operator.Binding) *operator.Binding { return b.ReadsKind(configMapKind, issuer) })

	want := []string{"get", "list", "watch"}
	if got := ruleFor(rules, "", "configmaps"); got == nil || !cmp.Equal(got.Verbs, want) {
		t.Fatalf("configmaps rule = %+v", got)
	}
	if got := ruleFor(rules, "cert-manager.io", "issuers"); got == nil || !cmp.Equal(got.Verbs, want) {
		t.Fatalf("issuers rule = %+v", got)
	}
}

func TestWatchesKindGrantsTheSameVerbsAsReadsKind(t *testing.T) {
	rules := rulesOf(t, func(b *operator.Binding) *operator.Binding { return b.WatchesKind(configMapKind) })

	if got := ruleFor(rules, "", "configmaps"); got == nil || !cmp.Equal(got.Verbs, []string{"get", "list", "watch"}) {
		t.Fatalf("configmaps rule = %+v", got)
	}
}

func TestReadsAllKindsGrantsReadVerbsOnEveryResourceOfEveryGroup(t *testing.T) {
	rules := rulesOf(t, func(b *operator.Binding) *operator.Binding { return b.ReadsAllKinds() })

	got := ruleFor(rules, "*", "*")
	if got == nil || !cmp.Equal(got.Verbs, []string{"get", "list", "watch"}) {
		t.Fatalf("wildcard rule = %+v", got)
	}
}

func TestReadsLogsGrantsGetOnPodLogsOnly(t *testing.T) {
	rules := rulesOf(t, func(b *operator.Binding) *operator.Binding { return b.ReadsLogs() })

	got := ruleFor(rules, "", "pods/log")
	if got == nil || !cmp.Equal(got.Verbs, []string{"get"}) {
		t.Fatalf("pods/log rule = %+v", got)
	}
	if ruleFor(rules, "", "pods/exec") != nil {
		t.Fatal("ReadsLogs granted pods/exec")
	}
}

func TestAControllerWithoutTheReadDeclarationsGetsNoneOfTheRules(t *testing.T) {
	rules := rulesOf(t, func(b *operator.Binding) *operator.Binding { return b })

	if ruleFor(rules, "*", "*") != nil || ruleFor(rules, "", "pods/log") != nil || ruleFor(rules, "", "configmaps") != nil {
		t.Fatalf("rules = %+v", rules)
	}
}

func TestBuildWritesTheRulesOfKindReadsAndLogs(t *testing.T) {
	cluster := operatortest.New(t, operator.Options{Resources: fixture.Resources, Name: "caches", Group: fixture.GroupVersion.Group, Controllers: func(c *operator.Router, _ *operator.Config) {
		c.Reconcile(fixture.Reconcile).ReadsKind(configMapKind).ReadsLogs()
	}})
	dir := inTempProject(t)

	out := cluster.Operator().Command("build").AssertSuccess()

	data, err := os.ReadFile(filepath.Join(dir, "deploy/rbac/role.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"configmaps", "pods/log"} {
		if !strings.Contains(string(data), want) {
			t.Errorf("role.yaml lacks %s:\n%s", want, data)
		}
	}
	if strings.Contains(out.Stdout+out.Stderr, "ReadsAllKinds") {
		t.Fatalf("build warned about cluster-wide read without ReadsAllKinds: %s", out.Stdout+out.Stderr)
	}
}

func TestBuildWarnsThatReadsAllKindsGrantsClusterWideRead(t *testing.T) {
	cluster := operatortest.New(t, operator.Options{Resources: fixture.Resources, Name: "caches", Group: fixture.GroupVersion.Group, Controllers: func(c *operator.Router, _ *operator.Config) {
		c.Reconcile(fixture.Reconcile).ReadsAllKinds()
	}})
	dir := inTempProject(t)

	out := cluster.Operator().Command("build").AssertSuccess()

	data, err := os.ReadFile(filepath.Join(dir, "deploy/rbac/role.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "'*'") && !strings.Contains(string(data), `"*"`) {
		t.Errorf("role.yaml has no wildcard rule:\n%s", data)
	}
	if !strings.Contains(out.Stdout+out.Stderr, "cluster-wide") {
		t.Fatalf("no cluster-wide warning in %q", out.Stdout+out.Stderr)
	}
}

func webhookRulesOf(t *testing.T, bind func(*operator.Webhook) *operator.Webhook) []rbacv1.PolicyRule {
	t.Helper()
	rules, err := operator.Rules(operator.Options{Resources: fixture.Resources, Name: "caches", Controllers: func(c *operator.Router, _ *operator.Config) {
		bind(c.Validate(func(*operator.Request, *fixture.Cache, *fixture.Cache) error { return nil }))
	}})
	if err != nil {
		t.Fatal(err)
	}

	return rules
}

func TestAWebhookReadsKindGrantsReadVerbsOnTheResourceOfEachKind(t *testing.T) {
	rules := webhookRulesOf(t, func(w *operator.Webhook) *operator.Webhook { return w.ReadsKind(configMapKind) })

	if got := ruleFor(rules, "", "configmaps"); got == nil || !cmp.Equal(got.Verbs, []string{"get", "list", "watch"}) {
		t.Fatalf("configmaps rule = %+v", got)
	}
}

func TestAWebhookReadsAllKindsGrantsReadVerbsOnEveryResourceOfEveryGroup(t *testing.T) {
	rules := webhookRulesOf(t, func(w *operator.Webhook) *operator.Webhook { return w.ReadsAllKinds() })

	if got := ruleFor(rules, "*", "*"); got == nil || !cmp.Equal(got.Verbs, []string{"get", "list", "watch"}) {
		t.Fatalf("wildcard rule = %+v", got)
	}
}

func TestAWebhookReadsLogsGrantsGetOnPodLogsOnly(t *testing.T) {
	rules := webhookRulesOf(t, func(w *operator.Webhook) *operator.Webhook { return w.ReadsLogs() })

	if got := ruleFor(rules, "", "pods/log"); got == nil || !cmp.Equal(got.Verbs, []string{"get"}) {
		t.Fatalf("pods/log rule = %+v", got)
	}
	if ruleFor(rules, "", "pods/exec") != nil || ruleFor(rules, "*", "*") != nil {
		t.Fatalf("rules = %+v", rules)
	}
}

func TestAWebhookThatDeclaresNothingGrantsNoKindReadAndNoLogs(t *testing.T) {
	rules := webhookRulesOf(t, func(w *operator.Webhook) *operator.Webhook { return w })

	if ruleFor(rules, "*", "*") != nil || ruleFor(rules, "", "pods/log") != nil || ruleFor(rules, "", "configmaps") != nil {
		t.Fatalf("rules = %+v", rules)
	}
}

func TestBuildWritesTheRulesOfWebhookKindReadsAndLogs(t *testing.T) {
	cluster := operatortest.New(t, operator.Options{Resources: fixture.Resources, Name: "caches", Group: fixture.GroupVersion.Group, Controllers: func(c *operator.Router, _ *operator.Config) {
		c.Validate(func(*operator.Request, *fixture.Cache, *fixture.Cache) error { return nil }).ReadsKind(configMapKind).ReadsLogs()
	}})
	dir := inTempProject(t)

	out := cluster.Operator().Command("build").AssertSuccess()

	data, err := os.ReadFile(filepath.Join(dir, "deploy/rbac/role.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"configmaps", "pods/log"} {
		if !strings.Contains(string(data), want) {
			t.Errorf("role.yaml lacks %s:\n%s", want, data)
		}
	}
	if strings.Contains(out.Stdout+out.Stderr, "cluster-wide") {
		t.Fatalf("build warned about cluster-wide read without ReadsAllKinds: %s", out.Stdout+out.Stderr)
	}
}

func TestBuildWarnsThatAWebhookReadsAllKindsGrantsClusterWideRead(t *testing.T) {
	cluster := operatortest.New(t, operator.Options{Resources: fixture.Resources, Name: "caches", Group: fixture.GroupVersion.Group, Controllers: func(c *operator.Router, _ *operator.Config) {
		c.Validate(func(*operator.Request, *fixture.Cache, *fixture.Cache) error { return nil }).ReadsAllKinds()
	}})
	dir := inTempProject(t)

	out := cluster.Operator().Command("build").AssertSuccess()

	data, err := os.ReadFile(filepath.Join(dir, "deploy/rbac/role.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "'*'") && !strings.Contains(string(data), `"*"`) {
		t.Errorf("role.yaml has no wildcard rule:\n%s", data)
	}
	if !strings.Contains(out.Stdout+out.Stderr, "cluster-wide") {
		t.Fatalf("no cluster-wide warning in %q", out.Stdout+out.Stderr)
	}
}
