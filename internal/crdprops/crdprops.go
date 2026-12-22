// Package crdprops holds the CRD helpers shared by the generator, the manifests and the released-schema guard.
package crdprops

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"

	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

const ImmutableRule = "self == oldSelf"

var (
	celName     = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	celReserved = []string{"true", "false", "null", "in", "as", "break", "const", "continue", "else", "for", "function", "if", "import", "let", "loop", "package", "namespace", "return", "var", "void", "while"}
)

func OptionalImmutableRule(ident string) string {
	return fmt.Sprintf("has(self.%[1]s) == has(oldSelf.%[1]s) && (!has(self.%[1]s) || self.%[1]s == oldSelf.%[1]s)", ident)
}

func CELIdentifier(name string) (string, bool) {
	switch {
	case !celName.MatchString(name) || strings.Contains(name, "__"):
		return "", false
	case slices.Contains(celReserved, name):
		return "__" + name + "__", true
	}

	return name, true
}

func ChildDefaults(p apiextensionsv1.JSONSchemaProps) (*apiextensionsv1.JSON, error) {
	values := map[string]json.RawMessage{}
	for name, child := range p.Properties {
		if child.Default != nil {
			values[name] = child.Default.Raw
		}
	}
	if len(values) == 0 {
		return nil, nil
	}
	raw, err := json.Marshal(values)
	if err != nil {
		return nil, err
	}

	return &apiextensionsv1.JSON{Raw: raw}, nil
}

// Walk visits every property of p and of its item and map value schemas, children before parents.
// before is the same property in old, or nil when old has none.
func Walk(p, old *apiextensionsv1.JSONSchemaProps, visit func(parent *apiextensionsv1.JSONSchemaProps, name string, child, before *apiextensionsv1.JSONSchemaProps) error) error {
	if item := ItemSchema(p); item != nil {
		if err := Walk(item, ItemSchema(old), visit); err != nil {
			return err
		}
	}
	if value := ValueSchema(p); value != nil {
		if err := Walk(value, ValueSchema(old), visit); err != nil {
			return err
		}
	}
	for name, child := range p.Properties {
		var before *apiextensionsv1.JSONSchemaProps
		if old != nil {
			if b, ok := old.Properties[name]; ok {
				before = &b
			}
		}
		if err := Walk(&child, before, visit); err != nil {
			return err
		}
		if err := visit(p, name, &child, before); err != nil {
			return err
		}
		p.Properties[name] = child
	}

	return nil
}

// ItemSchema returns the item schema of a list property, or nil.
func ItemSchema(p *apiextensionsv1.JSONSchemaProps) *apiextensionsv1.JSONSchemaProps {
	if p == nil || p.Items == nil {
		return nil
	}

	return p.Items.Schema
}

// ValueSchema returns the value schema of a map property, or nil.
func ValueSchema(p *apiextensionsv1.JSONSchemaProps) *apiextensionsv1.JSONSchemaProps {
	if p == nil || p.AdditionalProperties == nil {
		return nil
	}

	return p.AdditionalProperties.Schema
}

// WithoutStatus converts obj to its generic form, without the status the API server owns.
func WithoutStatus(obj runtime.Object) (map[string]any, error) {
	fields, err := runtime.DefaultUnstructuredConverter.ToUnstructured(obj)
	if err != nil {
		return nil, err
	}
	delete(fields, "status")

	return fields, nil
}
