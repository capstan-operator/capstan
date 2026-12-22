package operator

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gkampitakis/go-snaps/snaps"
	"github.com/google/go-cmp/cmp"
	admissionv1 "k8s.io/api/admission/v1"
	admissionregistrationv1 "k8s.io/api/admissionregistration/v1"
	authenticationv1 "k8s.io/api/authentication/v1"
	autoscalingv1 "k8s.io/api/autoscaling/v1"
	autoscalingv2 "k8s.io/api/autoscaling/v2"
	corev1 "k8s.io/api/core/v1"
	eventsv1 "k8s.io/api/events/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"
	"sigs.k8s.io/yaml"
)

type recordedEvent struct{ typ, reason, note string }

type eventSink struct {
	mu         sync.Mutex
	events     []recordedEvent
	namespaces []string
	terminated map[string]bool
}

func (s *eventSink) client() client.Client {
	return fake.NewClientBuilder().WithScheme(Options{}.Scheme()).WithInterceptorFuncs(interceptor.Funcs{
		Create: func(_ context.Context, _ client.WithWatch, obj client.Object, _ ...client.CreateOption) error {
			ev, ok := obj.(*eventsv1.Event)
			if !ok {
				return nil
			}
			s.mu.Lock()
			defer s.mu.Unlock()
			if s.terminated[ev.Namespace] {
				return &apierrors.StatusError{ErrStatus: metav1.Status{
					Status:  metav1.StatusFailure,
					Code:    http.StatusForbidden,
					Reason:  metav1.StatusReasonForbidden,
					Details: &metav1.StatusDetails{Causes: []metav1.StatusCause{{Type: corev1.NamespaceTerminatingCause}}},
				}}
			}
			s.events = append(s.events, recordedEvent{ev.Type, ev.Reason, ev.Note})
			s.namespaces = append(s.namespaces, ev.Namespace)

			return nil
		},
	}).Build()
}

func (s *eventSink) recorded() []recordedEvent {
	s.mu.Lock()
	defer s.mu.Unlock()

	return append([]recordedEvent(nil), s.events...)
}

type seenByHandler struct {
	called    int
	objNil    bool
	oldName   string
	operation admissionv1.Operation
	user      authenticationv1.UserInfo
	dryRun    bool
}

func admitConfigMap(t *testing.T, w *Webhook, req admission.Request, sink *eventSink) admission.Response {
	t.Helper()
	raw, err := json.Marshal(&corev1.ConfigMap{Name: "theme", Namespace: "caches"})
	if err != nil {
		t.Fatal(err)
	}
	if req.Operation == admissionv1.Delete {
		req.OldObject.Raw = raw
	} else {
		req.Object.Raw = raw
	}
	w.subject = reflect.TypeFor[*corev1.ConfigMap]()
	handler := &admissionHandler{
		group:  &webhookGroup{phase: validatingPhase, handlers: []*Webhook{w}},
		reader: &reconciler{binding: &Binding{}, client: sink.client()},
		budget: time.Second,

		namespace: "ops",
	}

	return handler.Handle(t.Context(), req)
}

func validateConfigMaps(seen *seenByHandler, refuse error) *Webhook {
	router := &Router{webhooks: &[]*Webhook{}}

	return router.Validate(func(r *Request, obj, old *corev1.ConfigMap) error {
		seen.called++
		seen.objNil = obj == nil
		if old != nil {
			seen.oldName = old.Name
		}
		seen.operation, seen.user, seen.dryRun = r.Operation(), r.User(), r.DryRun()

		return refuse
	})
}

func deleteRequest(user authenticationv1.UserInfo, dryRun bool) admission.Request {
	req := admission.Request{
		Operation: admissionv1.Delete,
		UserInfo:  user,
		DryRun:    &dryRun}

	return req
}

func TestAHandlerThatRefusesADeleteDeniesItWithTheMessage(t *testing.T) {
	seen := &seenByHandler{}
	w := validateConfigMaps(seen, Invalid("metadata.name", "theme is protected")).OnDelete()

	resp := admitConfigMap(t, w, deleteRequest(authenticationv1.UserInfo{}, false), &eventSink{})

	if resp.Allowed || !strings.Contains(resp.Result.Message, "metadata.name: theme is protected") {
		t.Fatalf("response = %+v", resp.Result)
	}
}

func TestAHandlerThatAllowsADeleteLetsItThrough(t *testing.T) {
	seen := &seenByHandler{}
	w := validateConfigMaps(seen, nil).OnDelete()

	resp := admitConfigMap(t, w, deleteRequest(authenticationv1.UserInfo{}, false), &eventSink{})

	if !resp.Allowed {
		t.Fatalf("response = %+v", resp.Result)
	}
}

func TestOnADeleteTheHandlerGetsANilObjectAndTheObjectBeingDeletedAsOld(t *testing.T) {
	seen := &seenByHandler{}
	w := validateConfigMaps(seen, nil).OnDelete()

	admitConfigMap(t, w, deleteRequest(authenticationv1.UserInfo{}, false), &eventSink{})

	want := &seenByHandler{called: 1, objNil: true, oldName: "theme", operation: admissionv1.Delete, dryRun: false}
	if diff := cmp.Diff(want, seen, cmp.AllowUnexported(seenByHandler{})); diff != "" {
		t.Fatalf("seen mismatch (-want +got):\n%s", diff)
	}
}

func TestOnACreateAndOnAnUpdateTheHandlerGetsAnObjectAndTheOperation(t *testing.T) {
	for _, op := range []admissionv1.Operation{admissionv1.Create, admissionv1.Update} {
		t.Run(string(op), func(t *testing.T) {
			seen := &seenByHandler{}
			w := validateConfigMaps(seen, nil)
			req := admission.Request{
				Operation: op}

			admitConfigMap(t, w, req, &eventSink{})

			if seen.called != 1 || seen.objNil || seen.operation != op {
				t.Fatalf("seen = %+v", seen)
			}
		})
	}
}

func TestRequestUserCarriesTheNameGroupsAndExtraOfTheRequester(t *testing.T) {
	seen := &seenByHandler{}
	user := authenticationv1.UserInfo{
		Username: "system:serviceaccount:ops:cleaner",
		UID:      "u-1",
		Groups:   []string{"system:serviceaccounts", "system:serviceaccounts:ops"},
		Extra:    map[string]authenticationv1.ExtraValue{"scopes": {"admin"}},
	}

	admitConfigMap(t, validateConfigMaps(seen, nil).OnDelete(), deleteRequest(user, false), &eventSink{})

	if diff := cmp.Diff(user, seen.user); diff != "" {
		t.Fatalf("User() mismatch (-want +got):\n%s", diff)
	}
}

func TestRequestUserIsTheZeroValueOutsideAWebhook(t *testing.T) {
	r := NewRequest(&corev1.ConfigMap{})

	if !reflect.DeepEqual(r.User(), authenticationv1.UserInfo{}) || r.DryRun() || r.Operation() != "" {
		t.Fatalf("user = %+v, dry run = %v, operation = %q", r.User(), r.DryRun(), r.Operation())
	}
}

func TestAnEventRecordedByAHandlerIsRecordedOnTheObjectWithTheRequester(t *testing.T) {
	sink := &eventSink{}
	router := &Router{webhooks: &[]*Webhook{}}
	w := router.Validate(func(r *Request, _, old *corev1.ConfigMap) error {
		r.Event(Normal, "DeleteRequested", "%s asked to delete %s", r.User().Username, old.Name)

		return nil
	}).OnDelete()

	admitConfigMap(t, w, deleteRequest(authenticationv1.UserInfo{Username: "ada"}, false), sink)

	got := sink.recorded()
	if len(got) != 1 || got[0].reason != "DeleteRequested" || got[0].typ != string(Normal) || !strings.Contains(got[0].note, "ada asked to delete theme") {
		t.Fatalf("events = %+v", got)
	}
}

func TestAnEventRecordedByAHandlerIsDroppedOnADryRun(t *testing.T) {
	sink := &eventSink{}
	router := &Router{webhooks: &[]*Webhook{}}
	w := router.Validate(func(r *Request, _, _ *corev1.ConfigMap) error {
		r.Event(Normal, "DeleteRequested", "asked")

		return nil
	}).OnDelete()

	resp := admitConfigMap(t, w, deleteRequest(authenticationv1.UserInfo{Username: "ada"}, true), sink)

	if !resp.Allowed || len(sink.recorded()) != 0 {
		t.Fatalf("allowed = %v, events = %+v", resp.Allowed, sink.recorded())
	}
}

func TestAHandlerSeesADryRunThroughDryRun(t *testing.T) {
	seen := &seenByHandler{}

	admitConfigMap(t, validateConfigMaps(seen, nil).OnDelete(), deleteRequest(authenticationv1.UserInfo{}, true), &eventSink{})

	if !seen.dryRun {
		t.Fatal("DryRun() = false, want true")
	}
}

func TestAnEventIsRecordedEvenWhenTheHandlerRefusesTheDelete(t *testing.T) {
	sink := &eventSink{}
	router := &Router{webhooks: &[]*Webhook{}}
	w := router.Validate(func(r *Request, _, _ *corev1.ConfigMap) error {
		r.Event(Warning, "DeleteRefused", "no")

		return errors.New("protected")
	}).OnDelete()

	resp := admitConfigMap(t, w, deleteRequest(authenticationv1.UserInfo{}, false), sink)

	if resp.Allowed || len(sink.recorded()) != 1 {
		t.Fatalf("allowed = %v, events = %+v", resp.Allowed, sink.recorded())
	}
}

func webhookOptionsFor(bind func(*Router)) Options {
	return Options{Name: "caches", Controllers: func(c *Router, _ *Config) { bind(c) }}
}

func validatingConfigOf(t *testing.T, opts Options) *admissionregistrationv1.ValidatingWebhookConfiguration {
	t.Helper()
	validating, _, err := WebhookConfigurations(opts, "caches", "ops")
	if err != nil {
		t.Fatal(err)
	}

	return validating
}

func TestEachCombinationOfOperationsGivesTheMatchingRuleAndSideEffects(t *testing.T) {
	create, update, del := admissionregistrationv1.Create, admissionregistrationv1.Update, admissionregistrationv1.Delete
	tests := []struct {
		name string
		pick func(*Webhook) *Webhook
		want []admissionregistrationv1.OperationType
	}{
		{"none", func(w *Webhook) *Webhook { return w }, []admissionregistrationv1.OperationType{create, update}},
		{"create", (*Webhook).OnCreate, []admissionregistrationv1.OperationType{create}},
		{"update", (*Webhook).OnUpdate, []admissionregistrationv1.OperationType{update}},
		{"delete", (*Webhook).OnDelete, []admissionregistrationv1.OperationType{del}},
		{"create and update", func(w *Webhook) *Webhook { return w.OnCreate().OnUpdate() }, []admissionregistrationv1.OperationType{create, update}},
		{"create and delete", func(w *Webhook) *Webhook { return w.OnDelete().OnCreate() }, []admissionregistrationv1.OperationType{create, del}},
		{"update and delete", func(w *Webhook) *Webhook { return w.OnUpdate().OnDelete() }, []admissionregistrationv1.OperationType{update, del}},
		{"all three", func(w *Webhook) *Webhook { return w.OnDelete().OnUpdate().OnCreate() }, []admissionregistrationv1.OperationType{create, update, del}},
	}
	var rendered strings.Builder
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			opts := webhookOptionsFor(func(c *Router) {
				tt.pick(c.Validate(func(_ *Request, _, _ *corev1.ConfigMap) error { return nil }).WhereLabel("guard", "on"))
			})
			cfg := validatingConfigOf(t, opts)

			wh := cfg.Webhooks[0]
			if diff := cmp.Diff(tt.want, wh.Rules[0].Operations); diff != "" {
				t.Fatalf("operations mismatch (-want +got):\n%s", diff)
			}
			if *wh.SideEffects != admissionregistrationv1.SideEffectClassNoneOnDryRun {
				t.Fatalf("side effects = %s, want NoneOnDryRun", *wh.SideEffects)
			}
			out, err := yaml.Marshal(cfg)
			if err != nil {
				t.Fatal(err)
			}
			rendered.WriteString("# " + tt.name + "\n" + string(out) + "---\n")
		})
	}
	snaps.MatchSnapshot(t, rendered.String())
}

func TestHandlersWithDifferentOperationsGetOneWebhookEach(t *testing.T) {
	opts := webhookOptionsFor(func(c *Router) {
		c.Validate(func(_ *Request, _, _ *corev1.ConfigMap) error { return nil }).WhereLabel("guard", "on")
		c.Validate(func(_ *Request, _, _ *corev1.ConfigMap) error { return nil }).WhereLabel("guard", "on").OnDelete()
	})

	cfg := validatingConfigOf(t, opts)

	var names []string
	for _, wh := range cfg.Webhooks {
		names = append(names, wh.Name)
	}
	if diff := cmp.Diff([]string{"configmap.core.caches", "configmap-2.core.caches"}, names); diff != "" {
		t.Fatalf("names mismatch (-want +got):\n%s", diff)
	}
}

func TestAMutateHandlerWithOnDeleteFailsTheBuildWithAClearError(t *testing.T) {
	opts := webhookOptionsFor(func(c *Router) {
		c.Mutate(func(_ *Request, _ *corev1.ConfigMap) {}).WhereLabel("guard", "on").OnDelete()
	})

	_, _, err := WebhookConfigurations(opts, "caches", "ops")

	if err == nil || !strings.Contains(err.Error(), "mutate ConfigMap handler cannot use OnDelete") {
		t.Fatalf("err = %v", err)
	}
}

func TestAMutateHandlerWithOnCreateOnlyGetsACreateRule(t *testing.T) {
	opts := webhookOptionsFor(func(c *Router) {
		c.Mutate(func(_ *Request, _ *corev1.ConfigMap) {}).WhereLabel("guard", "on").OnCreate()
	})

	_, mutating, err := WebhookConfigurations(opts, "caches", "ops")
	if err != nil {
		t.Fatal(err)
	}

	got := mutating.Webhooks[0].Rules[0].Operations
	if diff := cmp.Diff([]admissionregistrationv1.OperationType{admissionregistrationv1.Create}, got); diff != "" {
		t.Fatalf("operations mismatch (-want +got):\n%s", diff)
	}
}

func TestAValidateHandlerWithoutOnDeleteKeepsTheCreateAndUpdateRuleAndNoneOnDryRunSideEffects(t *testing.T) {
	opts := webhookOptionsFor(func(c *Router) {
		c.Validate(func(_ *Request, _, _ *corev1.ConfigMap) error { return nil }).WhereLabel("guard", "on")
	})

	wh := validatingConfigOf(t, opts).Webhooks[0]

	if !reflect.DeepEqual(wh.Rules[0].Operations, []admissionregistrationv1.OperationType{"CREATE", "UPDATE"}) || *wh.SideEffects != admissionregistrationv1.SideEffectClassNoneOnDryRun {
		t.Fatalf("rule = %+v, side effects = %s", wh.Rules[0], *wh.SideEffects)
	}
}

func TestTheOperatorRefusesToStartWithAMutateHandlerThatUsesOnDelete(t *testing.T) {
	opts := webhookOptionsFor(func(c *Router) {
		c.Mutate(func(_ *Request, _ *corev1.ConfigMap) {}).WhereLabel("guard", "on").OnDelete()
	})

	_, err := webhooksOf(opts)

	if err == nil || !strings.Contains(err.Error(), "mutate ConfigMap handler cannot use OnDelete") {
		t.Fatalf("err = %v", err)
	}
}

func TestAnEventForATerminatingNamespaceIsCreatedInTheOperatorNamespace(t *testing.T) {
	sink := &eventSink{terminated: map[string]bool{"caches": true}}
	router := &Router{webhooks: &[]*Webhook{}}
	w := router.Validate(func(r *Request, _, _ *corev1.ConfigMap) error {
		r.Event(Normal, "DeleteRequested", "asked")

		return nil
	}).OnDelete()

	admitConfigMap(t, w, deleteRequest(authenticationv1.UserInfo{Username: "ada"}, false), sink)

	if got := sink.recorded(); len(got) != 1 || !slices.Equal(sink.namespaces, []string{"ops"}) {
		t.Fatalf("events = %+v in %v", got, sink.namespaces)
	}
}

func TestTwoVersionsOfOneKindGetDistinctWebhookNames(t *testing.T) {
	opts := webhookOptionsFor(func(c *Router) {
		c.Validate(func(_ *Request, _, _ *autoscalingv1.HorizontalPodAutoscaler) error { return nil }).WhereLabel("guard", "on")
		c.Validate(func(_ *Request, _, _ *autoscalingv2.HorizontalPodAutoscaler) error { return nil }).WhereLabel("guard", "on")
	})

	cfg := validatingConfigOf(t, opts)

	var names []string
	for _, wh := range cfg.Webhooks {
		names = append(names, wh.Name)
	}
	if diff := cmp.Diff([]string{"horizontalpodautoscaler.autoscaling.caches", "horizontalpodautoscaler-2.autoscaling.caches"}, names); diff != "" {
		t.Fatalf("names mismatch (-want +got):\n%s", diff)
	}
}
