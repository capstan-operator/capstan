package operator

import (
	"slices"
	"strings"
	"time"

	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/apimachinery/pkg/util/validation/field"
)

type nodeKind int

const (
	kindString nodeKind = iota
	kindInteger
	kindNumber
	kindBoolean
	kindQuantity
	kindIntOrString
	kindDuration
	kindObject
	kindMap
	kindList
	kindRaw
)

type node = apiextensionsv1.JSONSchemaProps

func kindOfNode(s *node) nodeKind {
	switch {
	case s.XIntOrString && s.Pattern != "":
		return kindQuantity
	case s.XIntOrString:
		return kindIntOrString
	case s.Format == "duration":
		return kindDuration
	}
	switch s.Type {
	case "string":
		return kindString
	case "integer":
		return kindInteger
	case "number":
		return kindNumber
	case "boolean":
		return kindBoolean
	case "array":
		return kindList
	case "object":
		switch {
		case len(s.Properties) > 0:
			return kindObject
		case s.AdditionalProperties != nil && s.AdditionalProperties.Schema != nil:
			return kindMap
		}
	}

	return kindRaw
}

func (k nodeKind) scalar() bool {
	return k != kindObject && k != kindMap && k != kindList && k != kindRaw
}

func itemsOf(s *node) *node {
	if s.Items == nil || s.Items.Schema == nil {
		return &node{}
	}

	return s.Items.Schema
}

func valuesOf(s *node) *node { return s.AdditionalProperties.Schema }

func isRequired(parent *node, name string) bool { return slices.Contains(parent.Required, name) }

func hasDefault(s *node) bool { return s.Default != nil }

func propertyNames(s *node) []string {
	names := make([]string, 0, len(s.Properties))
	for name := range s.Properties {
		names = append(names, name)
	}
	slices.SortFunc(names, func(a, b string) int {
		ra, rb := isRequired(s, a), isRequired(s, b)
		switch {
		case ra && !rb:
			return -1
		case rb && !ra:
			return 1
		}

		return strings.Compare(a, b)
	})

	return names
}

func normalizeNumbers(n *node, value any) any {
	switch kind := kindOfNode(n); v := value.(type) {
	case float64:
		if kind == kindInteger && v == float64(int64(v)) {
			return int64(v)
		}
	case map[string]any:
		for key, item := range v {
			switch kind {
			case kindObject:
				if child, ok := n.Properties[key]; ok {
					v[key] = normalizeNumbers(&child, item)
				}
			case kindMap:
				v[key] = normalizeNumbers(valuesOf(n), item)
			}
		}
	case []any:
		if kind == kindList {
			for i, item := range v {
				v[i] = normalizeNumbers(itemsOf(n), item)
			}
		}
	}

	return value
}

func durationErrors(n *node, value any, path *field.Path) field.ErrorList {
	var errs field.ErrorList
	kind := kindOfNode(n)
	switch v := value.(type) {
	case string:
		if _, err := time.ParseDuration(v); kind == kindDuration && err != nil {
			errs = append(errs, field.Invalid(path, v, "must be a duration such as 30s or 5m"))
		}
	case map[string]any:
		for key, item := range v {
			switch kind {
			case kindObject:
				if child, ok := n.Properties[key]; ok {
					errs = append(errs, durationErrors(&child, item, path.Child(key))...)
				}
			case kindMap:
				errs = append(errs, durationErrors(valuesOf(n), item, path.Key(key))...)
			}
		}
	case []any:
		if kind == kindList {
			for i, item := range v {
				errs = append(errs, durationErrors(itemsOf(n), item, path.Index(i))...)
			}
		}
	}

	return errs
}
