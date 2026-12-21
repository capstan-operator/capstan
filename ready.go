package operator

import (
	"fmt"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/cli-utils/pkg/kstatus/status"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const (
	readyType          = "Ready"
	reasonReady        = "Ready"
	reasonFailed       = "Failed"
	reasonProvisioning = "Provisioning"
	reasonProgressing  = "Progressing"
)

type verdict struct {
	status  metav1.ConditionStatus
	reason  string
	message string
}

func computeReady(objs []client.Object) (verdict, error) {
	v, _, err := computeReadyDetail(objs)

	return v, err
}

func computeReadyDetail(objs []client.Object) (verdict, []objectStatus, error) {
	var provisioning, progressing, failed []string
	details := make([]objectStatus, 0, len(objs))
	for _, obj := range objs {
		fields, err := runtime.DefaultUnstructuredConverter.ToUnstructured(obj)
		if err != nil {
			return verdict{}, nil, err
		}
		res, err := status.Compute(&unstructured.Unstructured{Object: fields})
		if err != nil {
			return verdict{}, nil, fmt.Errorf("%T %s: %w", obj, obj.GetName(), err)
		}

		details = append(details, objectStatus{kind: kindName(obj), namespace: obj.GetNamespace(), name: obj.GetName(), status: string(res.Status), message: res.Message})
		line := fmt.Sprintf("%s %s: %s", obj.GetObjectKind().GroupVersionKind().Kind, obj.GetName(), res.Message)
		switch res.Status {
		case status.CurrentStatus:
		case status.NotFoundStatus:
			provisioning = append(provisioning, line)
		case status.FailedStatus:
			failed = append(failed, line)
		default:
			progressing = append(progressing, line)
		}
	}

	switch {
	case len(failed) > 0:
		return verdict{metav1.ConditionFalse, reasonFailed, strings.Join(failed, "; ")}, details, nil
	case len(provisioning) > 0:
		return verdict{metav1.ConditionFalse, reasonProvisioning, strings.Join(provisioning, "; ")}, details, nil
	case len(progressing) > 0:
		return verdict{metav1.ConditionFalse, reasonProgressing, strings.Join(progressing, "; ")}, details, nil
	}

	return verdict{metav1.ConditionTrue, reasonReady, fmt.Sprintf("%d applied objects are current", len(objs))}, details, nil
}

func (v verdict) withOverride(r *Readiness) verdict {
	if r == nil {
		return v
	}
	condStatus := r.Status
	if condStatus == "" {
		if r.Ready {
			condStatus = metav1.ConditionTrue
		} else {
			condStatus = metav1.ConditionFalse
		}
	}

	return verdict{condStatus, r.Reason, r.Message}
}
