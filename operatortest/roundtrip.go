package operatortest

import (
	"reflect"
	"testing"

	"github.com/google/go-cmp/cmp"
	"k8s.io/apimachinery/pkg/api/equality"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/capstan-operator/capstan"
)

// AssertRoundTrip fails the test unless obj comes back unchanged after it is converted to the hub version Hub and back, the way the API server converts it.
func AssertRoundTrip[Hub any, PH interface {
	*Hub
	client.Object
}, Old client.Object](t testing.TB, opts operator.Options, obj Old) {
	t.Helper()
	hubVersion, ok := operator.GroupVersionOf(opts, PH(new(Hub)))
	if !ok {
		t.Errorf("%T is not a registered resource", new(Hub))
		return
	}
	oldVersion, ok := operator.GroupVersionOf(opts, obj)
	if !ok {
		t.Errorf("%T is not a registered resource", obj)
		return
	}

	hub, err := operator.ConvertTo(opts, obj, hubVersion)
	if err != nil {
		t.Errorf("convert %T to %s: %v", obj, hubVersion, err)
		return
	}
	back, err := operator.ConvertTo(opts, hub, oldVersion)
	if err != nil {
		t.Errorf("convert %T back to %s: %v", hub, oldVersion, err)
		return
	}

	stripLostFields(opts, back)
	want := obj.DeepCopyObject().(client.Object)
	want.GetObjectKind().SetGroupVersionKind(oldVersion.WithKind(reflect.TypeOf(obj).Elem().Name()))
	if !equality.Semantic.DeepEqual(want, back) {
		t.Errorf("%T changed in a round trip through %s (-before +after):\n%s", obj, hubVersion, cmp.Diff(want, back))
	}
}

func stripLostFields(opts operator.Options, obj client.Object) {
	annotations := obj.GetAnnotations()
	delete(annotations, operator.LostFieldsAnnotation(opts, obj))
	if len(annotations) == 0 {
		annotations = nil
	}
	obj.SetAnnotations(annotations)
}
