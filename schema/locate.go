package schema

import (
	"reflect"
	"strings"

	"github.com/capstan-operator/capstan/internal/jsontag"
)

func locate(spec, ptr reflect.Value) (string, reflect.Type, bool) {
	return walk(spec.Elem(), ptr.Pointer(), ptr.Type().Elem(), nil)
}

func walk(v reflect.Value, addr uintptr, want reflect.Type, path []string) (string, reflect.Type, bool) {
	for i := range v.NumField() {
		sf := v.Type().Field(i)
		tag := jsontag.Parse(sf)
		if tag.Skip || !sf.IsExported() && !sf.Anonymous {
			continue
		}

		fv := v.Field(i)
		next := path
		if !tag.Inline {
			next = append(path[:len(path):len(path)], tag.Name)
		}

		if fv.Type() == want && fv.Addr().Pointer() == addr && !tag.Inline {
			return strings.Join(next, "."), want, true
		}
		if fv.Kind() == reflect.Struct {
			if p, t, ok := walk(fv, addr, want, next); ok {
				return p, t, true
			}
		}
	}

	return "", nil, false
}
