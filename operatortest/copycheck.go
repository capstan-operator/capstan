package operatortest

import (
	"fmt"
	"reflect"
	"testing"
	"time"

	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/capstan-operator/capstan"
)

const maxFillDepth = 6

var (
	quantityType = reflect.TypeFor[resource.Quantity]()
	timeType     = reflect.TypeFor[time.Time]()
	locationType = reflect.TypeFor[time.Location]()
)

func assertCopiesOfRegisteredResources(t testing.TB, opts operator.Options) {
	t.Helper()
	for _, custom := range append(opts.CustomTypes(), opts.RequiredTypes()...) {
		if err := copyProblem(custom.Object); err != nil {
			t.Fatalf("%v", err)
		}
	}
}

func copyProblem(obj client.Object) error {
	source := reflect.New(reflect.TypeOf(obj).Elem())
	fill(source.Elem(), 0)

	original, ok := source.Interface().(client.Object)
	if !ok {
		return fmt.Errorf("%T is not a client.Object", obj)
	}
	duplicate := original.DeepCopyObject()
	if !reflect.DeepEqual(original, duplicate) {
		return fmt.Errorf("%T: the copy is not equal to the original, check DeepCopyObject", obj)
	}
	if shared := sharedMemory(reflect.ValueOf(original), reflect.ValueOf(duplicate)); shared != "" {
		return fmt.Errorf("%T: the copy shares memory with the original at %s, check DeepCopyObject", obj, shared)
	}

	return nil
}

func fill(v reflect.Value, depth int) {
	if depth > maxFillDepth || !v.CanSet() {
		return
	}
	switch v.Type() {
	case quantityType:
		v.Set(reflect.ValueOf(resource.MustParse("5Gi")))

		return
	case timeType:
		v.Set(reflect.ValueOf(time.Unix(1_700_000_000, 0).UTC()))

		return
	case reflect.TypeFor[metav1.Time]():
		v.Set(reflect.ValueOf(metav1.NewTime(time.Unix(1_700_000_000, 0).UTC())))

		return
	}

	switch v.Kind() {
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		v.SetInt(3)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		v.SetUint(3)
	case reflect.Float32, reflect.Float64:
		v.SetFloat(1.5)
	case reflect.String:
		v.SetString("x")
	case reflect.Pointer:
		v.Set(reflect.New(v.Type().Elem()))
		fill(v.Elem(), depth+1)
	case reflect.Slice:
		v.Set(reflect.MakeSlice(v.Type(), 1, 1))
		fill(v.Index(0), depth+1)
	case reflect.Array:
		for i := range v.Len() {
			fill(v.Index(i), depth+1)
		}
	case reflect.Map:
		v.Set(reflect.MakeMap(v.Type()))
		key, value := reflect.New(v.Type().Key()).Elem(), reflect.New(v.Type().Elem()).Elem()
		fill(key, depth+1)
		fill(value, depth+1)
		v.SetMapIndex(key, value)
	case reflect.Struct:
		for _, field := range v.Fields() {
			fill(field, depth+1)
		}
	}
}

func sharedMemory(original, duplicate reflect.Value) string {
	owned := map[uintptr]string{}
	reachable(original, "", owned)
	for address, path := range reachableFrom(duplicate) {
		if _, ok := owned[address]; ok {
			return path
		}
	}

	return ""
}

func reachableFrom(v reflect.Value) map[uintptr]string {
	out := map[uintptr]string{}
	reachable(v, "", out)

	return out
}

func remember(out map[uintptr]string, address uintptr, path string) bool {
	if _, seen := out[address]; address == 0 || seen {
		return false
	}
	out[address] = path

	return true
}

func reachable(v reflect.Value, path string, out map[uintptr]string) {
	switch v.Kind() {
	case reflect.Pointer:
		if v.Type().Elem() != locationType && v.Type().Elem().Size() > 0 && remember(out, v.Pointer(), path) {
			reachable(v.Elem(), path, out)
		}
	case reflect.Slice:
		if v.Len() > 0 && v.Type().Elem().Size() > 0 && remember(out, v.Pointer(), path) {
			reachableSlice(v, path, out)
		}
	case reflect.Map:
		if v.Len() > 0 && remember(out, v.Pointer(), path) {
			reachableMap(v, path, out)
		}
	case reflect.Struct:
		for sf, field := range v.Fields() {
			reachable(field, path+"."+sf.Name, out)
		}
	case reflect.Array:
		reachableSlice(v, path, out)
	case reflect.Interface:
		if !v.IsNil() {
			reachable(v.Elem(), path, out)
		}
	}
}

func reachableSlice(v reflect.Value, path string, out map[uintptr]string) {
	for i := range v.Len() {
		reachable(v.Index(i), fmt.Sprintf("%s[%d]", path, i), out)
	}
}

func reachableMap(v reflect.Value, path string, out map[uintptr]string) {
	for iter := v.MapRange(); iter.Next(); {
		reachable(iter.Value(), fmt.Sprintf("%s[%v]", path, iter.Key()), out)
	}
}
