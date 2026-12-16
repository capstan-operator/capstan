package crd

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/intstr"
)

const quantityPattern = `^(\+|-)?(([0-9]+(\.[0-9]*)?)|(\.[0-9]+))(([KMGTPE]i)|[numkMGTPE]|([eE](\+|-)?(([0-9]+(\.[0-9]*)?)|(\.[0-9]+))))?$`

var (
	quantityType   = reflect.TypeFor[resource.Quantity]()
	intOrStringTyp = reflect.TypeFor[intstr.IntOrString]()
	rawType        = reflect.TypeFor[runtime.RawExtension]()
	objectMetaType = reflect.TypeFor[metav1.ObjectMeta]()
	conditionType  = reflect.TypeFor[metav1.Condition]()
	timeTypes      = []reflect.Type{reflect.TypeFor[metav1.Time](), reflect.TypeFor[metav1.MicroTime](), reflect.TypeFor[time.Time]()}
	durationTypes  = []reflect.Type{reflect.TypeFor[metav1.Duration](), reflect.TypeFor[time.Duration]()}
)

type props = apiextensionsv1.JSONSchemaProps

type builder struct {
	visiting map[reflect.Type]bool
	docs     *Docs
}

func (b *builder) schemaOf(t reflect.Type) (props, error) {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}

	switch {
	case t == quantityType:
		return props{XIntOrString: true, AnyOf: []props{{Type: "integer"}, {Type: "string"}}, Pattern: quantityPattern}, nil
	case t == intOrStringTyp:
		return props{XIntOrString: true, AnyOf: []props{{Type: "integer"}, {Type: "string"}}}, nil
	case t == rawType:
		return props{Type: "object", XPreserveUnknownFields: new(true)}, nil
	case t == objectMetaType:
		return props{Type: "object"}, nil
	case slices.Contains(timeTypes, t):
		return props{Type: "string", Format: "date-time"}, nil
	case slices.Contains(durationTypes, t):
		return props{Type: "string", Format: "duration"}, nil
	}

	switch t.Kind() {
	case reflect.String:
		return props{Type: "string"}, nil
	case reflect.Bool:
		return props{Type: "boolean"}, nil
	case reflect.Int8, reflect.Int16, reflect.Int, reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return props{Type: "integer"}, nil
	case reflect.Int32:
		return props{Type: "integer", Format: "int32"}, nil
	case reflect.Int64:
		return props{Type: "integer", Format: "int64"}, nil
	case reflect.Float32:
		return props{Type: "number", Format: "float"}, nil
	case reflect.Float64:
		return props{Type: "number", Format: "double"}, nil
	case reflect.Interface:
		return props{XPreserveUnknownFields: new(true)}, nil
	case reflect.Slice:
		return b.sliceOf(t)
	case reflect.Map:
		return b.mapOf(t)
	case reflect.Struct:
		return b.structOf(t)
	}

	return props{}, fmt.Errorf("type %s has no schema", t)
}

func (b *builder) sliceOf(t reflect.Type) (props, error) {
	if t.Elem().Kind() == reflect.Uint8 {
		return props{Type: "string", Format: "byte"}, nil
	}
	items, err := b.schemaOf(t.Elem())
	if err != nil {
		return props{}, err
	}
	out := props{Type: "array", Items: &apiextensionsv1.JSONSchemaPropsOrArray{Schema: &items}}
	if t.Elem() == conditionType {
		out.XListType = new("map")
		out.XListMapKeys = []string{"type"}
	}

	return out, nil
}

func (b *builder) mapOf(t reflect.Type) (props, error) {
	if t.Key().Kind() != reflect.String {
		return props{}, fmt.Errorf("map key of %s must be a string", t)
	}
	value, err := b.schemaOf(t.Elem())
	if err != nil {
		return props{}, err
	}

	return props{Type: "object", AdditionalProperties: &apiextensionsv1.JSONSchemaPropsOrBool{Allows: true, Schema: &value}}, nil
}

func (b *builder) structOf(t reflect.Type) (props, error) {
	if b.visiting[t] {
		return props{}, fmt.Errorf("type %s contains itself", t)
	}
	b.visiting[t] = true
	defer delete(b.visiting, t)

	out := props{Type: "object", Properties: map[string]props{}}
	if err := b.addFields(&out, t); err != nil {
		return props{}, err
	}
	if t == conditionType {
		constrainCondition(&out)
	}
	sample := reflect.New(t).Interface()
	if r, ok := sample.(ruler); ok {
		rules := r.Rules()
		if err := rules.Validate(); err != nil {
			return props{}, err
		}
		if err := applyTo(&out, rules); err != nil {
			return props{}, err
		}
	}
	if err := defaultParents(&out); err != nil {
		return props{}, err
	}
	if s, ok := sample.(schemer); ok {
		s.Schema(&out)
	}

	return out, nil
}

func (b *builder) addFields(out *props, t reflect.Type) error {
	for sf := range t.Fields() {
		name, opts, _ := strings.Cut(sf.Tag.Get("json"), ",")
		if err := b.addField(out, t, sf, name, opts); err != nil {
			return err
		}
	}

	return nil
}

func (b *builder) addField(out *props, t reflect.Type, sf reflect.StructField, name, opts string) error {
	switch {
	case name == "-" && opts == "":
		return nil
	case !sf.IsExported() && !sf.Anonymous:
		return nil
	case opts == "inline" || sf.Anonymous && name == "":
		inner := sf.Type
		for inner.Kind() == reflect.Pointer {
			inner = inner.Elem()
		}

		return b.addFields(out, inner)
	}
	if name == "" {
		name = sf.Name
	}

	prop, err := b.schemaOf(sf.Type)
	if err != nil {
		return fmt.Errorf("%s.%s: %w", t.Name(), sf.Name, err)
	}
	if prop.Description == "" {
		prop.Description = b.docs.fieldDoc(t, sf)
	}
	out.Properties[name] = prop
	if prop.Type != "object" && !strings.Contains(opts, "omitempty") && !strings.Contains(opts, "omitzero") {
		out.Required = append(out.Required, name)
	}

	return nil
}

func constrainCondition(p *props) {
	condition := func(name string, edit func(*props)) {
		f := p.Properties[name]
		edit(&f)
		p.Properties[name] = f
	}
	condition("type", func(f *props) {
		f.MaxLength = new(int64(316))
		f.Pattern = `^([a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*/)?(([A-Za-z0-9][-A-Za-z0-9_.]*)?[A-Za-z0-9])$`
	})
	condition("status", func(f *props) {
		f.Enum = []apiextensionsv1.JSON{{Raw: []byte(`"True"`)}, {Raw: []byte(`"False"`)}, {Raw: []byte(`"Unknown"`)}}
	})
	condition("observedGeneration", func(f *props) { f.Minimum = new(0.0) })
	condition("reason", func(f *props) {
		f.MinLength = new(int64(1))
		f.MaxLength = new(int64(1024))
		f.Pattern = `^[A-Za-z]([A-Za-z0-9_,:]*[A-Za-z0-9_])?$`
	})
	condition("message", func(f *props) { f.MaxLength = new(int64(32768)) })
}

func defaultParents(p *props) error {
	for name, child := range p.Properties {
		if child.Type != "object" || len(child.Properties) == 0 {
			continue
		}
		if err := defaultParents(&child); err != nil {
			return err
		}
		if child.Default == nil && len(child.Required) == 0 {
			value, err := childDefaults(child)
			if err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
			child.Default = value
		}
		p.Properties[name] = child
	}

	return nil
}

func childDefaults(p props) (*apiextensionsv1.JSON, error) {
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

// RefreshParentDefaults turns the {} default of an object in a released schema into the object of its children's defaults.
func RefreshParentDefaults(def *apiextensionsv1.CustomResourceDefinition) {
	for i := range def.Spec.Versions {
		if schema := def.Spec.Versions[i].Schema; schema != nil && schema.OpenAPIV3Schema != nil {
			refreshParents(schema.OpenAPIV3Schema)
		}
	}
}

func refreshParents(p *props) {
	for name, child := range p.Properties {
		refreshParents(&child)
		if child.Type == "object" && len(child.Required) == 0 && child.Default != nil && string(child.Default.Raw) == "{}" {
			if value, err := childDefaults(child); err == nil && value != nil {
				child.Default = value
			}
		}
		p.Properties[name] = child
	}
}

// DropAddedParentDefaults removes from current the default that the first defaulted child gave to an object with no properties in old.
func DropAddedParentDefaults(old, current *apiextensionsv1.CustomResourceDefinition) {
	for _, cv := range current.Spec.Versions {
		for _, ov := range old.Spec.Versions {
			if cv.Name == ov.Name && cv.Schema != nil && ov.Schema != nil && cv.Schema.OpenAPIV3Schema != nil && ov.Schema.OpenAPIV3Schema != nil {
				dropAddedParents(ov.Schema.OpenAPIV3Schema, cv.Schema.OpenAPIV3Schema)
			}
		}
	}
}

func dropAddedParents(old, current *props) {
	for name, child := range current.Properties {
		before, ok := old.Properties[name]
		if !ok {
			continue
		}
		dropAddedParents(&before, &child)
		if child.Type == "object" && before.Type == "object" && len(before.Properties) == 0 && before.AdditionalProperties == nil && !isTrue(before.XPreserveUnknownFields) && before.Default == nil && child.Default != nil {
			if value, err := childDefaults(child); err == nil && value != nil && string(value.Raw) == string(child.Default.Raw) {
				child.Default = nil
			}
		}
		current.Properties[name] = child
	}
}

func isTrue(b *bool) bool { return b != nil && *b }
