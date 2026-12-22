package operator

import (
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	admissionregistrationv1 "k8s.io/api/admissionregistration/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/apiutil"

	"github.com/capstan-operator/capstan/crd"
)

const (
	webhookTimeoutSeconds = 10
	webhookServicePort    = 443
	namespaceNameLabel    = "kubernetes.io/metadata.name"
)

type webhookPhase string

const (
	validatingPhase webhookPhase = "validate"
	mutatingPhase   webhookPhase = "mutate"
)

// FieldError is a validation error about one field of the object. Invalid builds it.
type FieldError struct {
	Field   string
	Message string
}

func (e *FieldError) Error() string {
	if e.Field == "" {
		return e.Message
	}

	return e.Field + ": " + e.Message
}

// Invalid returns an error about a field, such as "spec.passwordSecret". A Validate handler returns it to refuse the object.
func Invalid(field, format string, args ...any) error {
	return &FieldError{Field: field, Message: fmt.Sprintf(format, args...)}
}

// Webhook is one Validate or Mutate handler of a router.
type Webhook struct {
	phase           webhookPhase
	subject         reflect.Type
	run             func(r *Request, obj, old client.Object) error
	objectLabels    map[string]string
	namespaceLabels map[string]string
	reads           []readKind
	kindReads       []kindRead
	allKinds        bool
	logs            bool
	operations      []admissionregistrationv1.OperationType
}

// Validate adds a handler that can refuse a create or an update. old is nil on create.
// With OnDelete the handler runs on a delete, with a nil obj and the object being deleted as old.
func (c *Router) Validate[T client.Object](fn func(r *Request, obj, old T) error) *Webhook {
	w := &Webhook{
		phase:   validatingPhase,
		subject: reflect.TypeFor[T](),
		run: func(r *Request, obj, old client.Object) error {
			var current, previous T
			if obj != nil {
				current = obj.(T)
			}
			if old != nil {
				previous = old.(T)
			}

			return fn(r, current, previous)
		},
	}
	*c.webhooks = append(*c.webhooks, w)

	return w
}

// Mutate adds a handler that changes an object before it is stored.
func (c *Router) Mutate[T client.Object](fn func(r *Request, obj T)) *Webhook {
	w := &Webhook{
		phase:   mutatingPhase,
		subject: reflect.TypeFor[T](),
		run: func(r *Request, obj, _ client.Object) error {
			fn(r, obj.(T))

			return nil
		},
	}
	*c.webhooks = append(*c.webhooks, w)

	return w
}

// OnCreate limits a handler to the operations you name with OnCreate, OnUpdate and OnDelete.
// Without any of them it runs on create and update. OnDelete is for Validate only, on a Mutate handler it makes build and the operator fail.
// On a create old is nil. On a delete obj is nil and old is the object being deleted, and Request.Operation tells the cases apart.
func (w *Webhook) OnCreate() *Webhook { return w.on(admissionregistrationv1.Create) }

// OnUpdate adds update to the operations of a handler. See OnCreate.
func (w *Webhook) OnUpdate() *Webhook { return w.on(admissionregistrationv1.Update) }

// OnDelete adds delete to the operations of a Validate handler. See OnCreate.
// The webhook declares side effects NoneOnDryRun, so an event that the handler records with Request.Event is dropped on a dry run.
func (w *Webhook) OnDelete() *Webhook { return w.on(admissionregistrationv1.Delete) }

func (w *Webhook) on(op admissionregistrationv1.OperationType) *Webhook {
	if !slices.Contains(w.operations, op) {
		w.operations = append(w.operations, op)
	}

	return w
}

var defaultOperations = []admissionregistrationv1.OperationType{admissionregistrationv1.Create, admissionregistrationv1.Update}

func (w *Webhook) effectiveOperations() []admissionregistrationv1.OperationType {
	if len(w.operations) == 0 {
		return defaultOperations
	}
	order := []admissionregistrationv1.OperationType{admissionregistrationv1.Create, admissionregistrationv1.Update, admissionregistrationv1.Delete}

	return slices.DeleteFunc(slices.Clone(order), func(op admissionregistrationv1.OperationType) bool { return !slices.Contains(w.operations, op) })
}

// WhereLabel limits the handler to objects that carry the label. Several Where calls must all match.
func (w *Webhook) WhereLabel(key, value string) *Webhook {
	if w.objectLabels == nil {
		w.objectLabels = map[string]string{}
	}
	w.objectLabels[key] = value

	return w
}

// WhereNamespaceLabel limits the handler to objects in a namespace that carries the label. Several Where calls must all match.
func (w *Webhook) WhereNamespaceLabel(key, value string) *Webhook {
	if w.namespaceLabels == nil {
		w.namespaceLabels = map[string]string{}
	}
	w.namespaceLabels[key] = value

	return w
}

// Reads declares that the handler reads objects of kind U that no controller declares.
func (w *Webhook) Reads[U any, PU interface {
	*U
	client.Object
}]() *Webhook {
	typ := reflect.TypeFor[U]()
	for _, k := range w.reads {
		if k.typ == typ {
			return w
		}
	}
	w.reads = append(w.reads, readKind{typ: typ, new: func() client.Object { return PU(new(U)) }})

	return w
}

// ReadsKind declares that the handler reads objects of these kinds with Request.GetKind and Request.ListKind, without a Go type.
// The kinds are cached as unstructured objects.
func (w *Webhook) ReadsKind(gvks ...schema.GroupVersionKind) *Webhook {
	w.kindReads = withKindReads(w.kindReads, gvks, false, false)

	return w
}

// ReadsClusterKind is ReadsKind for cluster-scoped kinds the scheme does not know. Build puts the read permission in the ClusterRole.
func (w *Webhook) ReadsClusterKind(gvks ...schema.GroupVersionKind) *Webhook {
	w.kindReads = withKindReads(w.kindReads, gvks, false, true)

	return w
}

// ReadsAllKinds declares that the handler reads objects of any kind with Request.GetKind and Request.ListKind.
// Build gives the operator read access to every resource in every group.
// The reads go to the API server without a cache.
func (w *Webhook) ReadsAllKinds() *Webhook {
	w.allKinds = true

	return w
}

// ReadsLogs declares that the handler reads pod logs with Request.Logs, capped at 1 MiB and at the time the API server gives the webhook.
// Build gives the operator the pods/log permission.
func (w *Webhook) ReadsLogs() *Webhook {
	w.logs = true

	return w
}

func (w *Webhook) newSubject() client.Object {
	return reflect.New(w.subject.Elem()).Interface().(client.Object)
}

type webhookGroup struct {
	phase           webhookPhase
	gvk             schema.GroupVersionKind
	custom          bool
	clusterScoped   bool
	operations      []admissionregistrationv1.OperationType
	objectLabels    map[string]string
	namespaceLabels map[string]string
	index           int
	handlers        []*Webhook
}

func (g *webhookGroup) groupOrCore() string {
	if g.gvk.Group == "" {
		return "core"
	}

	return g.gvk.Group
}

func (g *webhookGroup) suffix() string {
	if g.index == 0 {
		return ""
	}

	return fmt.Sprintf("-%d", g.index+1)
}

func (g *webhookGroup) path() string {
	return fmt.Sprintf("/%s/%s/%s/%s%s", g.phase, g.groupOrCore(), g.gvk.Version, strings.ToLower(g.gvk.Kind), g.suffix())
}

func (g *webhookGroup) name(operatorName string) string {
	return fmt.Sprintf("%s%s.%s.%s", strings.ToLower(g.gvk.Kind), g.suffix(), g.groupOrCore(), operatorName)
}

func selectorKey(labels map[string]string) string {
	keys := slices.Sorted(maps.Keys(labels))
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = k + "=" + labels[k]
	}

	return strings.Join(parts, ",")
}

func webhookGroups(opts Options) ([]*webhookGroup, error) {
	router := routerOf(opts)
	kinds := opts.mustKinds()
	scheme := kinds.scheme

	var groups []*webhookGroup
	byKey := map[string]*webhookGroup{}
	perKind := map[string]int{}
	var errs []error
	for _, w := range *router.webhooks {
		subject := w.newSubject()
		gvk, err := apiutil.GVKForObject(subject, scheme)
		if err != nil {
			errs = append(errs, fmt.Errorf("%T is not in Options.Resources or Options.Requires, add operator.KindOf(...) to one of them in bootstrap: %w", subject, err))
			continue
		}
		custom := kinds.isCustom(subject)
		if !custom && len(w.objectLabels) == 0 && len(w.namespaceLabels) == 0 {
			errs = append(errs, fmt.Errorf("%s %s handler on the %s %s needs WhereLabel or WhereNamespaceLabel, or it would run on every object of the cluster", w.phase, gvk.Kind, kinds.describe(subject), gvk.Kind))
			continue
		}

		if w.phase == mutatingPhase && slices.Contains(w.operations, admissionregistrationv1.Delete) {
			errs = append(errs, fmt.Errorf("mutate %s handler cannot use OnDelete, an object that is deleted cannot be changed, use Validate", gvk.Kind))
			continue
		}

		scoped := clusterScoped(subject)
		if scoped && gvk.Kind != "Namespace" && len(w.namespaceLabels) > 0 && len(w.objectLabels) == 0 {
			errs = append(errs, fmt.Errorf("%s %s handler on the cluster-scoped %s cannot use WhereNamespaceLabel alone, a cluster-scoped object has no namespace, so the webhook would run on every object: add WhereLabel", w.phase, gvk.Kind, gvk.Kind))
			continue
		}

		key := strings.Join([]string{string(w.phase), fmt.Sprint(w.effectiveOperations()), gvk.String(), selectorKey(w.objectLabels), selectorKey(w.namespaceLabels)}, "|")
		g, ok := byKey[key]
		if !ok {
			kindKey := string(w.phase) + "|" + gvk.GroupKind().String()
			g = &webhookGroup{phase: w.phase, gvk: gvk, custom: custom, clusterScoped: scoped, operations: w.effectiveOperations(), objectLabels: w.objectLabels, namespaceLabels: w.namespaceLabels, index: perKind[kindKey]}
			perKind[kindKey]++
			byKey[key] = g
			groups = append(groups, g)
		}
		g.handlers = append(g.handlers, w)
	}

	return groups, errors.Join(errs...)
}

func (g *webhookGroup) webhook(opts Options, target deployment) admissionregistrationv1.ValidatingWebhook {
	policy := admissionregistrationv1.Ignore
	if g.custom {
		policy = admissionregistrationv1.Fail
	}

	wh := admissionregistrationv1.ValidatingWebhook{
		Name: g.name(opts.Name),
		ClientConfig: admissionregistrationv1.WebhookClientConfig{Service: &admissionregistrationv1.ServiceReference{
			Name:      target.service,
			Namespace: target.namespace,
			Path:      new(g.path()),
			Port:      new(int32(webhookServicePort)),
		}},
		Rules: []admissionregistrationv1.RuleWithOperations{{
			Operations:  g.operations,
			APIGroups:   []string{g.gvk.Group},
			APIVersions: []string{g.gvk.Version},
			Resources:   []string{crd.Resource(g.gvk.Kind)},
		}},
		FailurePolicy:           &policy,
		MatchPolicy:             new(admissionregistrationv1.Equivalent),
		SideEffects:             new(admissionregistrationv1.SideEffectClassNoneOnDryRun),
		TimeoutSeconds:          new(int32(webhookTimeoutSeconds)),
		AdmissionReviewVersions: []string{"v1"},
	}
	if len(g.objectLabels) > 0 {
		wh.ObjectSelector = &metav1.LabelSelector{MatchLabels: maps.Clone(g.objectLabels)}
	}
	if len(g.namespaceLabels) > 0 || !g.custom {
		selector := &metav1.LabelSelector{}
		if len(g.namespaceLabels) > 0 {
			selector.MatchLabels = maps.Clone(g.namespaceLabels)
		}
		if !g.custom {
			selector.MatchExpressions = []metav1.LabelSelectorRequirement{{
				Key:      namespaceNameLabel,
				Operator: metav1.LabelSelectorOpNotIn,
				Values:   []string{target.namespace},
			}}
		}
		wh.NamespaceSelector = selector
	}
	if target.watchNamespace != "" {
		wh.NamespaceSelector = watchNamespaceSelector(wh.NamespaceSelector, target.watchNamespace)
	}

	return wh
}

func watchNamespaceSelector(selector *metav1.LabelSelector, watchNamespace string) *metav1.LabelSelector {
	if selector == nil {
		selector = &metav1.LabelSelector{}
	}
	selector.MatchExpressions = append(selector.MatchExpressions, metav1.LabelSelectorRequirement{
		Key:      namespaceNameLabel,
		Operator: metav1.LabelSelectorOpIn,
		Values:   []string{watchNamespace},
	})

	return selector
}

func checkWebhookScope(groups []*webhookGroup, target deployment) error {
	if target.watchNamespace == "" {
		return nil
	}
	var errs []error
	for _, g := range groups {
		if g.clusterScoped {
			errs = append(errs, fmt.Errorf("--watch-namespace cannot be used: the %s %s webhook is on a cluster-scoped kind, which no namespace holds", g.phase, g.gvk.Kind))

			continue
		}
		if !g.custom && target.watchNamespace == target.namespace {
			errs = append(errs, fmt.Errorf("--watch-namespace=%s is the operator namespace: the %s %s webhook skips that namespace, so it would match nothing", target.watchNamespace, g.phase, g.gvk.Kind))
		}
	}

	return errors.Join(errs...)
}

func webhookConfigurations(opts Options, target deployment) (*admissionregistrationv1.ValidatingWebhookConfiguration, *admissionregistrationv1.MutatingWebhookConfiguration, error) {
	groups, err := webhookGroups(opts)
	if err != nil {
		return nil, nil, err
	}
	if err := checkWebhookScope(groups, target); err != nil {
		return nil, nil, err
	}
	labels := map[string]string{"app.kubernetes.io/name": opts.Name}

	var validating *admissionregistrationv1.ValidatingWebhookConfiguration
	var mutating *admissionregistrationv1.MutatingWebhookConfiguration
	for _, g := range groups {
		wh := g.webhook(opts, target)
		switch g.phase {
		case validatingPhase:
			if validating == nil {
				validating = &admissionregistrationv1.ValidatingWebhookConfiguration{
					APIVersion: "admissionregistration.k8s.io/v1", Kind: "ValidatingWebhookConfiguration",
					Name: opts.Name, Labels: labels,
				}
			}
			validating.Webhooks = append(validating.Webhooks, wh)
		case mutatingPhase:
			if mutating == nil {
				mutating = &admissionregistrationv1.MutatingWebhookConfiguration{
					APIVersion: "admissionregistration.k8s.io/v1", Kind: "MutatingWebhookConfiguration",
					Name: opts.Name, Labels: labels,
				}
			}
			mutating.Webhooks = append(mutating.Webhooks, admissionregistrationv1.MutatingWebhook{
				Name:                    wh.Name,
				ClientConfig:            wh.ClientConfig,
				Rules:                   wh.Rules,
				FailurePolicy:           wh.FailurePolicy,
				MatchPolicy:             wh.MatchPolicy,
				NamespaceSelector:       wh.NamespaceSelector,
				ObjectSelector:          wh.ObjectSelector,
				SideEffects:             wh.SideEffects,
				TimeoutSeconds:          wh.TimeoutSeconds,
				AdmissionReviewVersions: wh.AdmissionReviewVersions,
				ReinvocationPolicy:      new(admissionregistrationv1.NeverReinvocationPolicy),
			})
		}
	}

	return validating, mutating, nil
}

// WebhookConfigurations returns the validating and mutating configurations of the Validate and Mutate handlers, nil for a kind of handler that is not used.
func WebhookConfigurations(opts Options, service, namespace string) (*admissionregistrationv1.ValidatingWebhookConfiguration, *admissionregistrationv1.MutatingWebhookConfiguration, error) {
	return webhookConfigurations(opts, deployment{service: service, namespace: namespace}.withDefaults(opts))
}
