package operator

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"

	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const maxConversionBody = 7 * 1024 * 1024

type conversionServer struct{ kinds *kindSet }

func (c conversionServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var review apiextensionsv1.ConversionReview
	r.Body = http.MaxBytesReader(w, r.Body, maxConversionBody)
	if err := json.NewDecoder(r.Body).Decode(&review); err != nil || review.Request == nil {
		http.Error(w, "the body is not a ConversionReview", http.StatusBadRequest)
		return
	}

	response := &apiextensionsv1.ConversionResponse{UID: review.Request.UID}
	converted, err := convertAll(c.kinds, review.Request.Objects, review.Request.DesiredAPIVersion)
	if err != nil {
		response.Result = metav1.Status{Status: metav1.StatusFailure, Message: err.Error()}
	} else {
		response.ConvertedObjects = converted
		response.Result = metav1.Status{Status: metav1.StatusSuccess}
	}

	review.Request = nil
	review.Response = response
	review.SetGroupVersionKind(apiextensionsv1.SchemeGroupVersion.WithKind("ConversionReview"))
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(review)
}

func convertAll(set *kindSet, objects []runtime.RawExtension, desired string) ([]runtime.RawExtension, error) {
	gv, err := schema.ParseGroupVersion(desired)
	if err != nil {
		return nil, fmt.Errorf("desired version %q: %w", desired, err)
	}
	out := make([]runtime.RawExtension, len(objects))
	for i, raw := range objects {
		converted, err := convertRaw(set, raw.Raw, gv)
		if err != nil {
			return nil, err
		}
		out[i] = runtime.RawExtension{Raw: converted}
	}

	return out, nil
}

func convertRaw(set *kindSet, raw []byte, gv schema.GroupVersion) ([]byte, error) {
	var meta metav1.TypeMeta
	if err := json.Unmarshal(raw, &meta); err != nil {
		return nil, err
	}
	gvk := meta.GroupVersionKind()
	if gvk.GroupVersion() == gv {
		return raw, nil
	}
	typ, ok := set.typeOf(gvk)
	if !ok {
		return nil, fmt.Errorf("%s is not a kind of this operator", gvk)
	}
	obj := reflect.New(typ.Elem()).Interface().(client.Object)
	if err := json.Unmarshal(raw, obj); err != nil {
		return nil, fmt.Errorf("decode %s: %w", gvk, err)
	}
	converted, err := convertTo(set, obj, gv)
	if err != nil {
		return nil, err
	}

	return json.Marshal(converted)
}
