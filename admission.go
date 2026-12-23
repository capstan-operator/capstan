package operator

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	jsonpatch "github.com/evanphx/json-patch/v5"
	admissionv1 "k8s.io/api/admission/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/manager"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"
)

const admissionBudget = webhookTimeoutSeconds*time.Second - time.Second

type admissionHandler struct {
	group  *webhookGroup
	reader *reconciler
	budget time.Duration

	namespace string
}

func newAdmissionHandler(g *webhookGroup, mgr manager.Manager, declared *Binding, namespace string) *admission.Webhook {
	reader := &reconciler{
		binding: declared,
		client:  mgr.GetClient(),
		cache:   mgr.GetCache(),
		api:     mgr.GetAPIReader(),
		mapper:  mgr.GetRESTMapper(),
		webhook: true,
	}

	return &admission.Webhook{Handler: &admissionHandler{group: g, reader: reader, budget: admissionBudget, namespace: namespace}}
}

func declaredBinding(router *Router) *Binding {
	declared := &Binding{}
	for _, b := range *router.bindings {
		declared.owned = append(declared.owned, b.owned...)
		declared.reads = append(declared.reads, b.reads...)
		declared.kindReads = withKindReads(declared.kindReads, kindsOf(b.kindReads), false, false)
		declared.allKinds = declared.allKinds || b.allKinds
		declared.logs = declared.logs || b.logs
	}
	for _, w := range *router.webhooks {
		declared.reads = append(declared.reads, w.reads...)
		declared.kindReads = withKindReads(declared.kindReads, kindsOf(w.kindReads), false, false)
		declared.allKinds = declared.allKinds || w.allKinds
		declared.logs = declared.logs || w.logs
	}

	return declared
}

func kindsOf(reads []kindRead) []schema.GroupVersionKind {
	gvks := make([]schema.GroupVersionKind, len(reads))
	for i, k := range reads {
		gvks[i] = k.gvk
	}

	return gvks
}

func (h *admissionHandler) Handle(ctx context.Context, req admission.Request) admission.Response {
	resp := h.decide(ctx, req)
	noteAdmission(ctx, resp, h.group.phase == mutatingPhase)

	return resp
}

func (h *admissionHandler) decide(ctx context.Context, req admission.Request) admission.Response {
	ctx, cancel := context.WithTimeout(withApplication(ctx), h.budget)
	defer cancel()

	deleting := req.Operation == admissionv1.Delete
	raw := req.Object.Raw
	if deleting {
		raw = req.OldObject.Raw
	}
	obj := h.group.handlers[0].newSubject()
	if err := json.Unmarshal(raw, obj); err != nil {
		return admission.Errored(http.StatusBadRequest, fmt.Errorf("decode the object: %w", err))
	}
	if obj.GetNamespace() == "" {
		obj.SetNamespace(req.Namespace)
	}
	var old client.Object
	if !deleting && len(req.OldObject.Raw) > 0 {
		old = h.group.handlers[0].newSubject()
		if err := json.Unmarshal(req.OldObject.Raw, old); err != nil {
			return admission.Errored(http.StatusBadRequest, fmt.Errorf("decode the old object: %w", err))
		}
	}

	request := h.request(ctx, obj)
	request.user = req.UserInfo
	request.operation = req.Operation
	request.dryRun = req.DryRun != nil && *req.DryRun
	if old != nil {
		request.redactor.noteObjects(old)
	}
	defer h.recordEvents(ctx, request, obj)
	if h.group.phase == mutatingPhase {
		return h.mutate(request, req, obj)
	}

	if deleting {
		return h.validate(request, req, nil, obj)
	}

	return h.validate(request, req, obj, old)
}

func (h *admissionHandler) request(ctx context.Context, obj client.Object) *Request {
	request := newRequest(ctx, obj)
	request.execDenied = true
	request.logsDenied = !h.reader.binding.logs
	request.webhook = true
	request.read = h.reader.reader(nil)
	request.get = h.reader.getter(nil)
	request.getKind = h.reader.kindGetter(nil)
	request.listKind = h.reader.kindLister(nil)

	return request
}

func (h *admissionHandler) mutate(request *Request, req admission.Request, obj client.Object) admission.Response {
	before, err := json.Marshal(obj)
	if err != nil {
		return admission.Errored(http.StatusInternalServerError, fmt.Errorf("encode the object: %w", err))
	}
	for _, w := range h.group.handlers {
		if err := w.run(request, obj, nil); err != nil {
			return h.refuse(request, req, err)
		}
	}
	if request.err != nil {
		return admission.Errored(http.StatusInternalServerError, request.redactor.error(request.err))
	}
	mutated, err := json.Marshal(obj)
	if err != nil {
		return admission.Errored(http.StatusInternalServerError, fmt.Errorf("encode the object: %w", err))
	}

	mergePatch, err := jsonpatch.CreateMergePatch(before, mutated)
	if err != nil {
		return admission.Errored(http.StatusInternalServerError, fmt.Errorf("diff the object: %w", err))
	}
	patched, err := jsonpatch.MergePatch(req.Object.Raw, mergePatch)
	if err != nil {
		return admission.Errored(http.StatusInternalServerError, fmt.Errorf("apply the changes to the object: %w", err))
	}

	return admission.PatchResponseFromRaw(req.Object.Raw, patched)
}

func (h *admissionHandler) validate(request *Request, req admission.Request, obj, old client.Object) admission.Response {
	var refusals []error
	for _, w := range h.group.handlers {
		if err := w.run(request, obj, old); err != nil {
			refusals = append(refusals, err)
		}
	}
	if request.err != nil {
		return admission.Errored(http.StatusInternalServerError, request.redactor.error(request.err))
	}
	if len(refusals) > 0 {
		return h.refuse(request, req, errors.Join(refusals...))
	}

	return admission.Allowed("")
}

func (h *admissionHandler) refuse(request *Request, req admission.Request, err error) admission.Response {
	var causes []metav1.StatusCause
	var messages []string
	for _, e := range flatten(err) {
		message := request.redactor.apply(plain(e))
		messages = append(messages, message)
		cause := metav1.StatusCause{Type: metav1.CauseTypeFieldValueInvalid, Message: message}
		if fe, ok := errors.AsType[*FieldError](e); ok {
			cause.Field, cause.Message = fe.Field, request.redactor.apply(fe.Message)
		}
		causes = append(causes, cause)
	}

	return admission.Response{Allowed: false, Result: &metav1.Status{
		Status:  metav1.StatusFailure,
		Code:    http.StatusUnprocessableEntity,
		Reason:  metav1.StatusReasonInvalid,
		Message: strings.Join(messages, "; "),
		Details: &metav1.StatusDetails{
			Group:  h.group.gvk.Group,
			Kind:   h.group.gvk.Kind,
			Name:   req.Name,
			Causes: causes,
		},
	}}
}

func flatten(err error) []error {
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		var out []error
		for _, e := range joined.Unwrap() {
			out = append(out, flatten(e)...)
		}

		return out
	}

	return []error{err}
}
