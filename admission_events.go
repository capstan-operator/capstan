package operator

import (
	"cmp"
	"context"
	"log/slog"
	"os"
	"strings"

	corev1 "k8s.io/api/core/v1"
	eventsv1 "k8s.io/api/events/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/apiutil"
)

const webhookReporter = "webhook"

func (h *admissionHandler) recordEvents(ctx context.Context, request *Request, obj client.Object) {
	if request.dryRun {
		return
	}
	for _, ev := range request.Events() {
		message := request.redactor.apply(ev.Message)
		h.logEvent(ctx, request, obj, ev, message)
		if err := h.writeEvent(ctx, obj, ev, message); err != nil {
			slog.ErrorContext(ctx, "record a webhook event", "reason", ev.Reason, "kind", kindName(obj), "namespace", obj.GetNamespace(), "name", obj.GetName(), "error", request.redactor.error(err))
		}
	}
}

func (h *admissionHandler) logEvent(ctx context.Context, request *Request, obj client.Object, ev Event, message string) {
	slog.InfoContext(ctx, "event recorded by a webhook",
		"reason", ev.Reason,
		"message", message,
		"kind", kindName(obj),
		"namespace", obj.GetNamespace(),
		"name", obj.GetName(),
		"user", request.user.Username,
		"groups", request.user.Groups,
		"operation", string(request.operation),
		"dry_run", request.dryRun,
	)
}

func (h *admissionHandler) writeEvent(ctx context.Context, obj client.Object, ev Event, message string) error {
	event, err := h.newEvent(obj, ev, message)
	if err != nil {
		return err
	}
	err = h.reader.client.Create(ctx, event)
	if !apierrors.HasStatusCause(err, corev1.NamespaceTerminatingCause) || h.namespace == "" {
		return err
	}
	event.Namespace = h.namespace
	event.ResourceVersion = ""

	return h.reader.client.Create(ctx, event)
}

func (h *admissionHandler) newEvent(obj client.Object, ev Event, message string) (*eventsv1.Event, error) {
	gvk, err := apiutil.GVKForObject(obj, h.reader.client.Scheme())
	if err != nil {
		return nil, err
	}
	namespace := obj.GetNamespace()
	if namespace == "" {
		namespace = metav1.NamespaceDefault
	}
	instance, _ := os.Hostname()

	return &eventsv1.Event{
		GenerateName: cmp.Or(obj.GetName(), obj.GetGenerateName(), strings.ToLower(gvk.Kind)) + "-", Namespace: namespace,
		EventTime: metav1.NowMicro(),
		Regarding: corev1.ObjectReference{
			APIVersion: gvk.GroupVersion().String(), Kind: gvk.Kind, Name: obj.GetName(), Namespace: obj.GetNamespace(),
			UID: obj.GetUID(), ResourceVersion: obj.GetResourceVersion(),
		},
		Type:                string(ev.Type),
		Reason:              ev.Reason,
		Action:              ev.Reason,
		Note:                message,
		ReportingController: webhookReporter,
		ReportingInstance:   webhookReporter + "-" + instance,
	}, nil
}
