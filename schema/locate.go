package schema

import (
	"reflect"
	"strings"
)

func locate(spec, ptr reflect.Value) (string, reflect.Type, bool) {
	return walk(spec.Elem(), ptr.Pointer(), ptr.Type().Elem(), nil)
}

func walk(v reflect.Value, addr uintptr, want reflect.Type, path []string) (string, reflect.Type, bool) {
	for i := range v.NumField() {
		sf := v.Type().Field(i)
		name, inline, skip := jsonName(sf)
		if skip || !sf.IsExported() && !sf.Anonymous {
			continue
		}

		fv := v.Field(i)
		next := path
		if !inline {
			next = append(path[:len(path):len(path)], name)
		}

		if fv.Type() == want && fv.Addr().Pointer() == addr && !inline {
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

func jsonName(sf reflect.StructField) (name string, inline, skip bool) {
	tag := sf.Tag.Get("json")
	if tag == "-" {
		return "", false, true
	}
	name, opts, _ := strings.Cut(tag, ",")
	if opts == "inline" || sf.Anonymous && name == "" {
		return "", true, false
	}
	if name == "" {
		name = sf.Name
	}

	return name, false, false
}
