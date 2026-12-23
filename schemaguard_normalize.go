package operator

import (
	"encoding/json"
	"slices"

	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"

	"github.com/capstan-operator/capstan/internal/crdprops"
)

type schemaProps = apiextensionsv1.JSONSchemaProps

func normalizeReleased(def *apiextensionsv1.CustomResourceDefinition) {
	for i := range def.Spec.Versions {
		schema := def.Spec.Versions[i].Schema
		if schema == nil || schema.OpenAPIV3Schema == nil {
			continue
		}
		_ = crdprops.Walk(schema.OpenAPIV3Schema, nil, func(parent *schemaProps, name string, child, _ *schemaProps) error {
			refreshParentDefault(child)
			moveOptionalImmutable(parent, name, child)

			return nil
		})
	}
}

func dropAddedParentDefaults(old, current *apiextensionsv1.CustomResourceDefinition) {
	for _, cv := range current.Spec.Versions {
		for _, ov := range old.Spec.Versions {
			if cv.Name != ov.Name || cv.Schema == nil || ov.Schema == nil || cv.Schema.OpenAPIV3Schema == nil || ov.Schema.OpenAPIV3Schema == nil {
				continue
			}
			pruneAddedDefaults(cv.Schema.OpenAPIV3Schema, ov.Schema.OpenAPIV3Schema)
		}
	}
}

func pruneAddedDefaults(child, before *schemaProps) {
	dropAddedDefault(child, before)
	for name, c := range child.Properties {
		var released *schemaProps
		if b, ok := before.Properties[name]; ok {
			released = &b
		}
		if released != nil {
			pruneAddedDefaults(&c, released)
			child.Properties[name] = c
		}
	}
	if item, old := crdprops.ItemSchema(child), crdprops.ItemSchema(before); item != nil && old != nil {
		pruneAddedDefaults(item, old)
	}
	if value, old := crdprops.ValueSchema(child), crdprops.ValueSchema(before); value != nil && old != nil {
		pruneAddedDefaults(value, old)
	}
}

func refreshParentDefault(child *schemaProps) {
	if child.Type != "object" || len(child.Required) != 0 || child.Default == nil || string(child.Default.Raw) != "{}" {
		return
	}
	if value, err := crdprops.ChildDefaults(*child); err == nil && value != nil {
		child.Default = value
	}
}

func dropAddedDefault(child, before *schemaProps) {
	if !releasedFields(before) || child.Type != "object" || child.Default == nil {
		return
	}
	generated, err := crdprops.ChildDefaults(*child)
	if err != nil || generated == nil || string(generated.Raw) != string(child.Default.Raw) {
		return
	}
	pruned := pruneDefault(generated.Raw, child, before)
	if string(pruned) == "{}" && before.Default == nil {
		child.Default = nil

		return
	}
	child.Default = &apiextensionsv1.JSON{Raw: pruned}
}

func releasedFields(p *schemaProps) bool {
	return p != nil && p.Type == "object" && p.AdditionalProperties == nil && !isTrue(p.XPreserveUnknownFields)
}

func pruneDefault(raw json.RawMessage, current, before *schemaProps) json.RawMessage {
	var values map[string]json.RawMessage
	if json.Unmarshal(raw, &values) == nil && values != nil {
		return pruneObjectDefault(raw, values, current, before)
	}
	var items []json.RawMessage
	if item := crdprops.ItemSchema(current); item != nil && json.Unmarshal(raw, &items) == nil {
		for i := range items {
			items[i] = pruneDefault(items[i], item, crdprops.ItemSchema(before))
		}
		if out, err := json.Marshal(items); err == nil {
			return out
		}
	}

	return raw
}

func pruneObjectDefault(raw json.RawMessage, values map[string]json.RawMessage, current, before *schemaProps) json.RawMessage {
	for name, value := range values {
		if releasedFields(before) && !hasProperty(before, name) {
			delete(values, name)

			continue
		}
		if c, ok := current.Properties[name]; ok {
			released := releasedChild(before, name)
			pruned := pruneDefault(value, &c, released)
			if string(pruned) == "{}" && releasedFields(released) && released.Default == nil {
				delete(values, name)

				continue
			}
			values[name] = pruned
		} else if v := crdprops.ValueSchema(current); v != nil {
			values[name] = pruneDefault(value, v, crdprops.ValueSchema(before))
		}
	}
	if out, err := json.Marshal(values); err == nil {
		return out
	}

	return raw
}

func hasProperty(p *schemaProps, name string) bool {
	_, ok := p.Properties[name]

	return ok
}

func releasedChild(before *schemaProps, name string) *schemaProps {
	if before == nil {
		return nil
	}
	if b, ok := before.Properties[name]; ok {
		return &b
	}

	return nil
}

func moveOptionalImmutable(parent *schemaProps, name string, child *schemaProps) {
	ident, ok := crdprops.CELIdentifier(name)
	at := slices.IndexFunc(child.XValidations, func(r apiextensionsv1.ValidationRule) bool { return r.Rule == crdprops.ImmutableRule })
	if !ok || at < 0 || slices.Contains(parent.Required, name) {
		return
	}
	parent.XValidations = append(parent.XValidations, apiextensionsv1.ValidationRule{Rule: crdprops.OptionalImmutableRule(ident), Message: child.XValidations[at].Message})
	child.XValidations = slices.Delete(child.XValidations, at, at+1)
	if len(child.XValidations) == 0 {
		child.XValidations = nil
	}
}
