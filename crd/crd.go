// Package crd builds CustomResourceDefinitions from Go types.
package crd

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation"
	"sigs.k8s.io/yaml"

	"github.com/capstan-operator/capstan/internal/crdprops"
	ruleschema "github.com/capstan-operator/capstan/schema"
)

type shortNamer interface{ ShortNames() []string }

type columner interface{ Columns() []Column }

type scoper interface{ Scope() Scope }

type annotator interface{ CRDAnnotations() map[string]string }

type deprecator interface{ Deprecated() string }

// Scope tells whether the objects of a kind live in a namespace or in the whole cluster.
type Scope = apiextensionsv1.ResourceScope

const (
	Namespaced = apiextensionsv1.NamespaceScoped
	Cluster    = apiextensionsv1.ClusterScoped
)

// ScopeOf returns the scope that obj declares with a Scope method, Namespaced by default.
func ScopeOf(obj any) Scope {
	if s, ok := obj.(scoper); ok {
		return s.Scope()
	}

	return Namespaced
}

type singleton interface{ Singleton() string }

// SingletonOf returns the only name a kind allows, from its Singleton method.
func SingletonOf(obj any) (string, bool) {
	if s, ok := obj.(singleton); ok {
		return s.Singleton(), true
	}

	return "", false
}

type ruler interface{ Rules() ruleschema.Rules }

type schemer interface {
	Schema(*apiextensionsv1.JSONSchemaProps)
}

// Column is a column of kubectl get after NAME. An empty Type means string.
type Column struct {
	Name     string
	Type     string
	JSONPath string
}

// ReadyColumn is the status of the Ready condition, the default first column.
func ReadyColumn() Column {
	return Column{Name: "Ready", JSONPath: readyPath + ".status"}
}

// AgeColumn is the age of the object, the default last column.
func AgeColumn() Column {
	return Column{Name: "Age", Type: "date", JSONPath: ".metadata.creationTimestamp"}
}

// ReadyReason is a column with the reason of the Ready condition.
func ReadyReason(name string) Column {
	return Column{Name: name, JSONPath: readyPath + ".reason"}
}

// ReadyMessage is a column with the message of the Ready condition.
func ReadyMessage(name string) Column {
	return Column{Name: name, JSONPath: readyPath + ".message"}
}

const readyPath = `.status.conditions[?(@.type=="Ready")]`

// Option changes how For builds a CRD.
type Option func(*builder)

// WithDocs puts the doc comments of the Go types into the schema descriptions.
func WithDocs(docs *Docs) Option {
	return func(b *builder) { b.docs = docs }
}

// For builds the CRD of the kind that obj has in the group version.
func For(gv schema.GroupVersion, obj runtime.Object, with ...Option) (*apiextensionsv1.CustomResourceDefinition, error) {
	t := reflect.TypeOf(obj)
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct {
		return nil, fmt.Errorf("%T is not a struct", obj)
	}

	b := &builder{visiting: map[reflect.Type]bool{}}
	for _, apply := range with {
		apply(b)
	}
	root, err := b.schemaOf(t)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", t.Name(), err)
	}
	if root.Description == "" {
		root.Description = b.docs.typeDoc(t)
	}
	if err := crdprops.Walk(&root, nil, defaultParent); err != nil {
		return nil, fmt.Errorf("%s: %w", t.Name(), err)
	}

	kind := t.Name()
	plural := Resource(kind)
	names := apiextensionsv1.CustomResourceDefinitionNames{
		Kind:     kind,
		ListKind: kind + "List",
		Plural:   plural,
		Singular: strings.ToLower(kind),
	}
	sample := reflect.New(t).Interface()
	if err := constrainValidations(&root, sample, kind); err != nil {
		return nil, err
	}
	if s, ok := sample.(shortNamer); ok {
		names.ShortNames = s.ShortNames()
	}

	return &apiextensionsv1.CustomResourceDefinition{
		APIVersion: "apiextensions.k8s.io/v1", Kind: "CustomResourceDefinition",
		Name: plural + "." + gv.Group, Annotations: annotationsOf(sample),
		Spec: apiextensionsv1.CustomResourceDefinitionSpec{
			Group:    gv.Group,
			Names:    names,
			Scope:    ScopeOf(sample),
			Versions: []apiextensionsv1.CustomResourceDefinitionVersion{versionOf(gv, root, sample)},
		},
	}, nil
}

func constrainValidations(root *apiextensionsv1.JSONSchemaProps, sample any, kind string) error {
	if name, ok := SingletonOf(sample); ok {
		if ScopeOf(sample) != Cluster {
			return fmt.Errorf("%s has a Singleton name, so it must be cluster-scoped", kind)
		}
		if problems := validation.IsDNS1123Subdomain(name); len(problems) > 0 {
			return fmt.Errorf("%s has the Singleton name %q, which is not a valid object name: %s", kind, name, strings.Join(problems, ", "))
		}
		root.XValidations = append(root.XValidations, apiextensionsv1.ValidationRule{
			Rule:    fmt.Sprintf("self.metadata.name == %q", name),
			Message: "the only allowed name is " + name,
		})
	}
	for i := range root.XValidations {
		if root.XValidations[i].FieldPath == "" {
			root.XValidations[i].FieldPath = ".metadata"
		}
	}

	return nil
}

func annotationsOf(sample any) map[string]string {
	if a, ok := sample.(annotator); ok {
		if src := a.CRDAnnotations(); len(src) > 0 {
			return maps.Clone(src)
		}
	}

	return nil
}

func versionOf(gv schema.GroupVersion, root apiextensionsv1.JSONSchemaProps, sample any) apiextensionsv1.CustomResourceDefinitionVersion {
	version := apiextensionsv1.CustomResourceDefinitionVersion{
		Name:    gv.Version,
		Served:  true,
		Storage: true,
		Schema:  &apiextensionsv1.CustomResourceValidation{OpenAPIV3Schema: &root},
	}
	if d, ok := sample.(deprecator); ok {
		version.Deprecated = true
		version.DeprecationWarning = new(d.Deprecated())
	}
	version.AdditionalPrinterColumns = printerColumns(sample, hasConditions(root.Properties["status"]))
	if status, ok := root.Properties["status"]; ok {
		version.Subresources = &apiextensionsv1.CustomResourceSubresources{
			Status: &apiextensionsv1.CustomResourceSubresourceStatus{},
		}
		if hasReplicas(root.Properties["spec"]) && hasReplicas(status) {
			version.Subresources.Scale = &apiextensionsv1.CustomResourceSubresourceScale{
				SpecReplicasPath:   ".spec.replicas",
				StatusReplicasPath: ".status.replicas",
				LabelSelectorPath:  new(".status.selector"),
			}
		}
	}

	return version
}

// Resource returns the plural resource name of a kind, such as "databases" for Database.
func Resource(kind string) string {
	if strings.HasSuffix(kind, "Settings") {
		return strings.ToLower(kind)
	}
	resource, _ := meta.UnsafeGuessKindToResource(schema.GroupVersionKind{Kind: kind})

	return resource.Resource
}

func hasReplicas(p props) bool {
	replicas, ok := p.Properties["replicas"]

	return ok && replicas.Type == "integer"
}

func hasConditions(status props) bool {
	conditions, ok := status.Properties["conditions"]

	return ok && conditions.XListType != nil && len(conditions.XListMapKeys) == 1 && conditions.XListMapKeys[0] == "type"
}

func printerColumns(obj any, conditions bool) []apiextensionsv1.CustomResourceColumnDefinition {
	columns := []Column{ReadyColumn(), AgeColumn()}
	if c, ok := obj.(columner); ok {
		columns = c.Columns()
	} else if !conditions {
		columns = nil
	}
	definitions := make([]apiextensionsv1.CustomResourceColumnDefinition, 0, len(columns))
	for _, column := range columns {
		definitions = append(definitions, apiextensionsv1.CustomResourceColumnDefinition{Name: column.Name, Type: cmp.Or(column.Type, "string"), JSONPath: column.JSONPath})
	}
	if len(definitions) == 0 {
		return nil
	}

	return definitions
}

func applyTo(target *props, rules ruleschema.Rules) error {
	var errs []error
	for _, f := range rules.Fields() {
		if err := update(target, strings.Split(f.Path, "."), func(parent *props, name string, field *props) error {
			return constrain(parent, name, field, f)
		}); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", f.Path, err))
		}
	}
	errs = append(errs, defaultConflicts(target, rules)...)
	for _, item := range rules.Items() {
		if err := update(target, strings.Split(item.Path, "."), func(_ *props, _ string, slice *props) error {
			if slice.Items == nil || slice.Items.Schema == nil {
				return errors.New("is not a list of objects")
			}

			return applyTo(slice.Items.Schema, item.Rules)
		}); err != nil {
			errs = append(errs, fmt.Errorf("%s[]: %w", item.Path, err))
		}
	}
	for _, c := range rules.CEL() {
		target.XValidations = append(target.XValidations, apiextensionsv1.ValidationRule{Rule: c.Rule, Message: c.Message})
	}

	return errors.Join(errs...)
}

func defaultConflicts(target *props, rules ruleschema.Rules) []error {
	var errs []error
	for _, f := range rules.Fields() {
		if !f.Constraints().HasDefault {
			continue
		}
		err := update(target, strings.Split(f.Path, "."), func(_ *props, _ string, field *props) error {
			if field.Type == "object" && hasChildDefault(*field) {
				return errors.New("has a default and its fields have defaults too: remove the default here and put the defaults on its fields, the framework computes the default of the object")
			}

			return nil
		})
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", f.Path, err))
		}
	}

	return errs
}

func update(p *props, path []string, edit func(parent *props, name string, child *props) error) error {
	child, ok := p.Properties[path[0]]
	if !ok {
		return fmt.Errorf("no property %q", path[0])
	}

	var err error
	if len(path) == 1 {
		err = edit(p, path[0], &child)
	} else {
		err = update(&child, path[1:], edit)
	}
	p.Properties[path[0]] = child

	return err
}

func constrain(parent *props, name string, field *props, f ruleschema.FieldRules) error {
	c := f.Constraints()
	switch field.Type {
	case "array":
		keepSet(&field.MinItems, toInt(c.Min))
		keepSet(&field.MaxItems, toInt(c.Max))
	case "string":
		keepSet(&field.MinLength, toInt(c.Min))
		keepSet(&field.MaxLength, toInt(c.Max))
	default:
		keepSet(&field.Minimum, c.Min)
		keepSet(&field.Maximum, c.Max)
	}
	if c.Pattern != "" {
		field.Pattern = c.Pattern
	}
	if len(c.In) > 0 {
		field.Enum = nil
	}
	for _, v := range c.In {
		raw, err := json.Marshal(v)
		if err != nil {
			return err
		}
		value := apiextensionsv1.JSON{Raw: raw}
		if !slices.ContainsFunc(field.Enum, func(e apiextensionsv1.JSON) bool { return string(e.Raw) == string(value.Raw) }) {
			field.Enum = append(field.Enum, value)
		}
	}
	if c.HasDefault {
		raw, err := json.Marshal(c.Default)
		if err != nil {
			return err
		}
		field.Default = &apiextensionsv1.JSON{Raw: raw}
		if !c.Required {
			parent.Required = slices.DeleteFunc(parent.Required, func(n string) bool { return n == name })
		}
	}
	if c.Required && !slices.Contains(parent.Required, name) {
		parent.Required = append(parent.Required, name)
	}
	if c.Deprecated != "" {
		field.Description = strings.TrimSpace("Deprecated: " + c.Deprecated + "\n" + field.Description)
	}
	if c.Immutable {
		if err := makeImmutable(parent, name, field, f.Path); err != nil {
			return err
		}
	}

	return nil
}

func makeImmutable(parent *props, name string, field *props, path string) error {
	message := path + " is immutable"
	if slices.Contains(parent.Required, name) {
		field.XValidations = append(field.XValidations, apiextensionsv1.ValidationRule{Rule: crdprops.ImmutableRule, Message: message})

		return nil
	}
	ident, ok := crdprops.CELIdentifier(name)
	if !ok {
		return fmt.Errorf("the field name %q cannot be used in a CEL rule, so Immutable cannot guard it", name)
	}
	parent.XValidations = append(parent.XValidations, apiextensionsv1.ValidationRule{Rule: crdprops.OptionalImmutableRule(ident), Message: message})

	return nil
}

func hasChildDefault(p props) bool {
	for _, child := range p.Properties {
		if child.Default != nil || hasChildDefault(child) {
			return true
		}
	}

	return false
}

func keepSet[T any](dst **T, v *T) {
	if v != nil {
		*dst = v
	}
}

func toInt(n *float64) *int64 {
	if n == nil {
		return nil
	}
	v := int64(*n)

	return &v
}

// YAML renders the CRD as a manifest, without the status the API server owns.
func YAML(def *apiextensionsv1.CustomResourceDefinition) ([]byte, error) {
	obj, err := crdprops.WithoutStatus(def)
	if err != nil {
		return nil, err
	}

	return yaml.Marshal(obj)
}

// MarshalJSON renders the CRDs as an indented JSON list, without the status the API server owns.
func MarshalJSON(defs []*apiextensionsv1.CustomResourceDefinition) ([]byte, error) {
	list := make([]map[string]any, len(defs))
	for i, def := range defs {
		obj, err := crdprops.WithoutStatus(def)
		if err != nil {
			return nil, err
		}
		list[i] = obj
	}

	data, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return nil, err
	}

	return append(data, '\n'), nil
}

// UnmarshalJSON reads the list that MarshalJSON wrote.
func UnmarshalJSON(data []byte) ([]*apiextensionsv1.CustomResourceDefinition, error) {
	var list []map[string]any
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := decoder.Decode(&list); err != nil {
		return nil, err
	}
	defs := make([]*apiextensionsv1.CustomResourceDefinition, len(list))
	for i, obj := range list {
		defs[i] = &apiextensionsv1.CustomResourceDefinition{}
		if err := runtime.DefaultUnstructuredConverter.FromUnstructured(exactNumbers(obj).(map[string]any), defs[i]); err != nil {
			return nil, err
		}
	}

	return defs, nil
}

func exactNumbers(v any) any {
	switch v := v.(type) {
	case map[string]any:
		for k, item := range v {
			v[k] = exactNumbers(item)
		}
	case []any:
		for i, item := range v {
			v[i] = exactNumbers(item)
		}
	case json.Number:
		if n, err := v.Int64(); err == nil {
			return n
		}
		if f, err := v.Float64(); err == nil {
			return f
		}
	}

	return v
}
