package operator

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	jsonpatch "github.com/evanphx/json-patch/v5"
	admissionv1 "k8s.io/api/admission/v1"
	admissionregistrationv1 "k8s.io/api/admissionregistration/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"
)

func TestAMutateHandlerThatChangesNothingSendsNoPatchForFieldsTheOperatorDoesNotKnow(t *testing.T) {
	router := &Router{webhooks: &[]*Webhook{}}
	w := router.Mutate(func(*Request, *corev1.ConfigMap) {})
	w.subject = reflect.TypeFor[*corev1.ConfigMap]()
	raw := `{"metadata":{"name":"theme","namespace":"caches"},"fieldFromANewerKubernetes":{"a":1},"data":{"k":"v"}}`
	handler := mutatingHandlerOf(w)

	resp := handler.Handle(t.Context(), admission.Request{
		Operation: admissionv1.Create, Namespace: "caches", Object: runtime.RawExtension{Raw: []byte(raw)}})

	if !resp.Allowed || len(resp.Patches) != 0 {
		t.Fatalf("allowed = %v, patches = %v", resp.Allowed, resp.Patches)
	}
}

func TestAMutateHandlerPatchesOnlyWhatItChangedAndKeepsFieldsTheOperatorDoesNotKnow(t *testing.T) {
	router := &Router{webhooks: &[]*Webhook{}}
	w := router.Mutate(func(_ *Request, cm *corev1.ConfigMap) { cm.Labels = map[string]string{"seen": "yes"} })
	w.subject = reflect.TypeFor[*corev1.ConfigMap]()
	raw := `{"metadata":{"name":"theme"},"fieldFromANewerKubernetes":{"a":1}}`

	resp := mutatingHandlerOf(w).Handle(t.Context(), admission.Request{
		Operation: admissionv1.Create, Namespace: "caches", Object: runtime.RawExtension{Raw: []byte(raw)}})

	labelled := false
	for _, p := range resp.Patches {
		if p.Operation == "remove" {
			t.Fatalf("patch removes %s", p.Path)
		}
		labelled = labelled || strings.HasPrefix(p.Path, "/metadata/labels")
	}
	if !labelled {
		t.Fatalf("patches = %v", resp.Patches)
	}
}

func TestWebhooksUnderAWatchNamespaceMatchOnlyThatNamespace(t *testing.T) {
	opts := webhookOptionsFor(func(c *Router) {
		c.Validate(func(_ *Request, _, _ *corev1.ConfigMap) error { return nil }).WhereLabel("guard", "on")
	})

	validating, _, err := webhookConfigurations(opts, deployment{service: "caches", namespace: "ops", watchNamespace: "team"}.withDefaults(opts))
	if err != nil {
		t.Fatal(err)
	}

	got := validating.Webhooks[0].NamespaceSelector.MatchExpressions
	want := metav1.LabelSelectorRequirement{Key: namespaceNameLabel, Operator: metav1.LabelSelectorOpIn, Values: []string{"team"}}
	if !slices.ContainsFunc(got, func(r metav1.LabelSelectorRequirement) bool {
		return r.Key == want.Key && r.Operator == want.Operator && slices.Equal(r.Values, want.Values)
	}) {
		t.Fatalf("selector = %+v", got)
	}
}

func TestWebhooksWithoutAWatchNamespaceKeepTheirSelector(t *testing.T) {
	opts := webhookOptionsFor(func(c *Router) {
		c.Validate(func(_ *Request, _, _ *corev1.ConfigMap) error { return nil }).WhereLabel("guard", "on")
	})

	validating, _, err := webhookConfigurations(opts, deployment{service: "caches", namespace: "ops"}.withDefaults(opts))
	if err != nil {
		t.Fatal(err)
	}

	for _, r := range validating.Webhooks[0].NamespaceSelector.MatchExpressions {
		if r.Operator == metav1.LabelSelectorOpIn {
			t.Fatalf("unexpected requirement %+v", r)
		}
	}
}

func TestEveryNonDeleteWebhookDeclaresNoneOnDryRunBecauseHandlersWriteEvents(t *testing.T) {
	opts := webhookOptionsFor(func(c *Router) {
		c.Validate(func(_ *Request, _, _ *corev1.ConfigMap) error { return nil }).WhereLabel("guard", "on").OnCreate()
		c.Mutate(func(*Request, *corev1.ConfigMap) {}).WhereLabel("guard", "on")
	})

	validating, mutating, err := WebhookConfigurations(opts, "caches", "ops")
	if err != nil {
		t.Fatal(err)
	}

	if *validating.Webhooks[0].SideEffects != admissionregistrationv1.SideEffectClassNoneOnDryRun || *mutating.Webhooks[0].SideEffects != admissionregistrationv1.SideEffectClassNoneOnDryRun {
		t.Fatalf("side effects = %s, %s", *validating.Webhooks[0].SideEffects, *mutating.Webhooks[0].SideEffects)
	}
}

func TestAMutateOnlyOperatorUnderAWatchNamespaceGetsTheEventsRole(t *testing.T) {
	opts := webhookOptionsFor(func(c *Router) { c.Mutate(func(*Request, *corev1.ConfigMap) {}).WhereLabel("guard", "on") })
	target := deployment{service: "caches", namespace: "ops", watchNamespace: "team"}.withDefaults(opts)
	groups, err := webhookGroups(opts)
	if err != nil {
		t.Fatal(err)
	}

	roles, err := rolesOf(opts, target, webhooksNeeded{groups: groups})
	if err != nil {
		t.Fatal(err)
	}

	var names []string
	for _, r := range roles {
		names = append(names, r.(interface{ GetName() string }).GetName())
	}
	if !slices.Contains(names, "caches-events") {
		t.Fatalf("roles = %v", names)
	}
}

func TestBuiltInClusterScopedKindsAreRecognised(t *testing.T) {
	for _, obj := range []any{
		&corev1.Namespace{}, &corev1.Node{}, &corev1.PersistentVolume{},
		&admissionregistrationv1.ValidatingAdmissionPolicy{}, &admissionregistrationv1.ValidatingAdmissionPolicyBinding{},
	} {
		if !builtinClusterScoped(reflect.TypeOf(obj)) {
			t.Errorf("%T is not cluster-scoped", obj)
		}
	}
	for _, obj := range []any{&corev1.ConfigMap{}, &corev1.Pod{}, &corev1.Secret{}} {
		if builtinClusterScoped(reflect.TypeOf(obj)) {
			t.Errorf("%T is cluster-scoped", obj)
		}
	}
}

func TestTheClusterScopedTableCoversEveryNonNamespacedKindOfK8sIoApi(t *testing.T) {
	out, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "k8s.io/api").Output()
	if err != nil {
		t.Skipf("go list: %v", err)
	}
	dir := strings.TrimSpace(string(out))

	var missing []string
	for _, file := range typeFilesOf(t, dir) {
		group, _, _ := strings.Cut(strings.TrimPrefix(file, dir+string(filepath.Separator)), string(filepath.Separator))
		for _, kind := range nonNamespacedKindsIn(t, file) {
			if !builtinClusterKinds[group+"/"+kind] {
				missing = append(missing, group+"/"+kind)
			}
		}
	}
	if len(missing) > 0 {
		t.Fatalf("missing from builtinClusterKinds: %v", missing)
	}
}

func typeFilesOf(t *testing.T, dir string) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, "*", "*", "types.go"))
	if err != nil {
		t.Fatal(err)
	}
	core, err := filepath.Glob(filepath.Join(dir, "core", "v1", "types.go"))
	if err != nil {
		t.Fatal(err)
	}

	return slices.Concat(files, core)
}

func nonNamespacedKindsIn(t *testing.T, file string) []string {
	t.Helper()
	parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for _, decl := range parsed.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Doc == nil || gen.Tok != token.TYPE {
			continue
		}
		if strings.Contains(gen.Doc.Text(), "+genclient:nonNamespaced") {
			kinds = append(kinds, gen.Specs[0].(*ast.TypeSpec).Name.Name)
		}
	}

	return kinds
}

func TestAClusterScopedBuiltInSubjectBlocksAWatchNamespace(t *testing.T) {
	opts := Options{Name: "nodes", Controllers: func(c *Router, _ *Config) {
		c.Reconcile(func(*Request, *corev1.Node) *Result { return nil })
	}}

	if !hasClusterScopedSubject(opts) {
		t.Fatal("a Node subject is not seen as cluster-scoped")
	}
}

func TestReadsClusterKindPutsTheReadPermissionInTheClusterRole(t *testing.T) {
	gvk := schema.GroupVersionKind{Group: "example.com", Version: "v1", Kind: "Region"}
	opts := Options{Name: "reader", Controllers: func(c *Router, _ *Config) {
		c.Reconcile(func(*Request, *corev1.ConfigMap) *Result { return nil }).ReadsClusterKind(gvk)
	}}

	scoped, err := RulesByScope(opts)
	if err != nil {
		t.Fatal(err)
	}

	if !rulesRead(scoped.Cluster, "example.com", "regions") || rulesRead(scoped.Namespaced, "example.com", "regions") {
		t.Fatalf("cluster = %+v, namespaced = %+v", scoped.Cluster, scoped.Namespaced)
	}
}

func TestReadsKindOfAnUnknownKindStaysInTheNamespacedRole(t *testing.T) {
	gvk := schema.GroupVersionKind{Group: "example.com", Version: "v1", Kind: "Region"}
	opts := Options{Name: "reader", Controllers: func(c *Router, _ *Config) {
		c.Reconcile(func(*Request, *corev1.ConfigMap) *Result { return nil }).ReadsKind(gvk)
	}}

	scoped, err := RulesByScope(opts)
	if err != nil {
		t.Fatal(err)
	}

	if !rulesRead(scoped.Namespaced, "example.com", "regions") {
		t.Fatalf("namespaced = %+v", scoped.Namespaced)
	}
}

func TestAWebhookReadsClusterKindPutsTheReadPermissionInTheClusterRole(t *testing.T) {
	gvk := schema.GroupVersionKind{Group: "example.com", Version: "v1", Kind: "Region"}
	opts := Options{Name: "reader", Controllers: func(c *Router, _ *Config) {
		c.Validate(func(*Request, *corev1.ConfigMap, *corev1.ConfigMap) error { return nil }).ReadsClusterKind(gvk)
	}}

	scoped, err := RulesByScope(opts)
	if err != nil {
		t.Fatal(err)
	}

	if !rulesRead(scoped.Cluster, "example.com", "regions") {
		t.Fatalf("cluster = %+v", scoped.Cluster)
	}
}

func TestTheLocalWebhookURLRefusesAQueryAFragmentAndUserInfo(t *testing.T) {
	for _, raw := range []string{"https://host:9443?x=1", "https://host:9443?", "https://host:9443#frag", "https://user:pw@host:9443", "https://host:9443/path", "http://host:9443"} {
		if _, err := parseLocalWebhookURL(raw); err == nil {
			t.Errorf("%q was accepted", raw)
		}
	}
	if _, err := parseLocalWebhookURL("https://host.docker.internal:9443"); err != nil {
		t.Fatal(err)
	}
}

func TestAnOperatorWithOnlyValidateHandlersMarksTheMutatingConfigurationStale(t *testing.T) {
	opts := webhookOptionsFor(func(c *Router) {
		c.Validate(func(_ *Request, _, _ *corev1.ConfigMap) error { return nil }).WhereLabel("guard", "on")
	})

	stale, err := staleLocalWebhooks(opts)
	if err != nil {
		t.Fatal(err)
	}

	if len(stale) != 1 {
		t.Fatalf("stale = %v", stale)
	}
	if _, ok := stale[0].(*admissionregistrationv1.MutatingWebhookConfiguration); !ok {
		t.Fatalf("stale = %T", stale[0])
	}
}

func TestAnOperatorWithBothKindsOfHandlerLeavesNoLocalConfigurationStale(t *testing.T) {
	stale, err := staleLocalWebhooks(lanternWebhookOptions())
	if err != nil {
		t.Fatal(err)
	}

	if len(stale) != 0 {
		t.Fatalf("stale = %v", stale)
	}
}

func TestALocalLeafWhoseKeyDoesNotMatchItsCertificateIsRegenerated(t *testing.T) {
	dir := t.TempDir()
	ca, err := ensureLocalCertificates(dir, "host.docker.internal", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	copyFile(t, filepath.Join(dir, keyFile), filepath.Join(dir, localCAKeyFile))

	again, err := ensureLocalCertificates(dir, "host.docker.internal", time.Now())

	if err != nil {
		t.Fatal(err)
	}
	if string(again) != string(ca) {
		t.Error("the CA changed when only the leaf key was wrong")
	}
	if err := verifyServed(dir, "host.docker.internal", again); err != nil {
		t.Error(err)
	}
}

func TestALocalCAWhoseKeyDoesNotMatchItsCertificateIsRegenerated(t *testing.T) {
	dir := t.TempDir()
	if _, err := ensureLocalCertificates(dir, "host.docker.internal", time.Now()); err != nil {
		t.Fatal(err)
	}
	copyFile(t, filepath.Join(dir, localCAKeyFile), filepath.Join(dir, keyFile))

	ca, err := ensureLocalCertificates(dir, "host.docker.internal", time.Now())

	if err != nil {
		t.Fatal(err)
	}
	if err := verifyServed(dir, "host.docker.internal", ca); err != nil {
		t.Error(err)
	}
	if _, _, err := readLocalCA(dir, time.Now()); err != nil {
		t.Errorf("the regenerated CA does not read back: %v", err)
	}
}

func copyFile(t *testing.T, to, from string) {
	t.Helper()
	data, err := os.ReadFile(from)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(to, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func rulesRead(rules []rbacv1.PolicyRule, group, resource string) bool {
	for _, r := range rules {
		if slices.Contains(r.APIGroups, group) && slices.Contains(r.Resources, resource) && slices.Contains(r.Verbs, "list") {
			return true
		}
	}

	return false
}

func mutatingHandlerOf(w *Webhook) *admissionHandler {
	return &admissionHandler{
		group:  &webhookGroup{phase: mutatingPhase, handlers: []*Webhook{w}},
		reader: &reconciler{binding: &Binding{}, client: (&eventSink{}).client()},
		budget: time.Second,

		namespace: "ops",
	}
}

func TestAMutateHandlerDefaultingAFieldInAnOmittedNestedStructGivesAPatchThatAppliesToTheRawObject(t *testing.T) {
	router := &Router{webhooks: &[]*Webhook{}}
	w := router.Mutate(func(_ *Request, pod *corev1.Pod) { pod.Status.Phase = corev1.PodRunning })
	w.subject = reflect.TypeFor[*corev1.Pod]()
	raw := `{"metadata":{"name":"web"},"futureField":true}`

	resp := mutatingHandlerOf(w).Handle(t.Context(), admission.Request{
		Operation: admissionv1.Create, Namespace: "caches", Object: runtime.RawExtension{Raw: []byte(raw)}})

	patch, err := json.Marshal(resp.Patches)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := jsonpatch.DecodePatch(patch)
	if err != nil {
		t.Fatal(err)
	}
	got, err := decoded.Apply([]byte(raw))
	if err != nil {
		t.Fatalf("the patch %s does not apply to the raw object: %v", patch, err)
	}
	var pod map[string]any
	if err := json.Unmarshal(got, &pod); err != nil {
		t.Fatal(err)
	}
	status, _ := pod["status"].(map[string]any)
	if status["phase"] != "Running" || pod["futureField"] != true {
		t.Fatalf("patched object = %s", got)
	}
}

func TestABuiltInWebhookOnTheWatchedNamespaceThatIsTheOperatorNamespaceMatchesNothingAndFailsTheBuild(t *testing.T) {
	opts := webhookOptionsFor(func(c *Router) {
		c.Validate(func(_ *Request, _, _ *corev1.ConfigMap) error { return nil }).WhereLabel("guard", "on")
	})

	_, _, err := webhookConfigurations(opts, deployment{service: "caches", namespace: "team", watchNamespace: "team"}.withDefaults(opts))

	if err == nil || !strings.Contains(err.Error(), "would match nothing") {
		t.Fatalf("err = %v", err)
	}
}

func TestAWebhookOnAClusterScopedKindWithANamespaceLabelFailsTheBuildEvenWithAnObjectLabel(t *testing.T) {
	opts := webhookOptionsFor(func(c *Router) {
		c.Validate(func(_ *Request, _, _ *corev1.Node) error { return nil }).WhereLabel("pool", "a").WhereNamespaceLabel("team", "a")
	})

	_, _, err := WebhookConfigurations(opts, "caches", "ops")

	if err == nil || !strings.Contains(err.Error(), "cannot use WhereNamespaceLabel") {
		t.Fatalf("err = %v", err)
	}
}

func TestAWebhookOnANamespaceWithANamespaceLabelStillBuilds(t *testing.T) {
	opts := webhookOptionsFor(func(c *Router) {
		c.Validate(func(_ *Request, _, _ *corev1.Namespace) error { return nil }).WhereNamespaceLabel("team", "a")
	})

	if _, _, err := WebhookConfigurations(opts, "caches", "ops"); err != nil {
		t.Fatal(err)
	}
}

func TestAWebhookOnAClusterScopedKindFailsTheBuildUnderAWatchNamespace(t *testing.T) {
	opts := webhookOptionsFor(func(c *Router) {
		c.Validate(func(_ *Request, _, _ *corev1.Node) error { return nil }).WhereLabel("guard", "on")
	})

	_, _, err := webhookConfigurations(opts, deployment{service: "caches", namespace: "ops", watchNamespace: "team"}.withDefaults(opts))

	if err == nil || !strings.Contains(err.Error(), "cluster-scoped kind") {
		t.Fatalf("err = %v", err)
	}
}

func TestAWebhookOnAClusterScopedKindBuildsWithoutAWatchNamespace(t *testing.T) {
	opts := webhookOptionsFor(func(c *Router) {
		c.Validate(func(_ *Request, _, _ *corev1.Node) error { return nil }).WhereLabel("guard", "on")
	})

	if _, _, err := WebhookConfigurations(opts, "caches", "ops"); err != nil {
		t.Fatal(err)
	}
}
