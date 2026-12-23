package schema

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
)

// Rule is a constraint on a field or on the whole spec.
type Rule interface {
	fmt.Stringer
	rule()
}

type fieldRule interface {
	Rule
	check(t reflect.Type) error
}

// FieldRules are the rules declared for one field of the spec.
type FieldRules struct {
	Path  string
	Type  reflect.Type
	Rules []Rule
}

// ItemRules are the rules of the elements of one slice field.
type ItemRules struct {
	Path  string
	Rules Rules
}

// Rules is what a spec declares: field rules, rules on slice items and CEL rules.
type Rules struct {
	spec   reflect.Type
	fields []FieldRules
	items  []ItemRules
	cel    []CELRule
	errs   []error
}

// For collects the rules of the struct that spec points to.
func For(spec any, rules ...Rule) Rules {
	v := reflect.ValueOf(spec)
	if v.Kind() != reflect.Pointer || v.IsNil() || v.Elem().Kind() != reflect.Struct {
		panic(fmt.Sprintf("schema.For: spec must be a non-nil pointer to a struct, got %T", spec))
	}

	out := Rules{spec: v.Elem().Type()}
	for _, r := range rules {
		switch r := r.(type) {
		case fieldDecl:
			out.addField(v, r)
		case eachDecl:
			out.addItems(v, r)
		case CELRule:
			out.cel = append(out.cel, r)
		default:
			out.errs = append(out.errs, fmt.Errorf("%s must be wrapped in schema.Field", r))
		}
	}

	return out
}

func (r *Rules) addField(spec reflect.Value, decl fieldDecl) {
	path, typ, ok := locate(spec, reflect.ValueOf(decl.ptr))
	if !ok {
		panic(fmt.Sprintf("schema.Field: %T does not point to a field of %s", decl.ptr, spec.Elem().Type()))
	}

	for _, existing := range r.fields {
		if existing.Path == path {
			r.errs = append(r.errs, fmt.Errorf("%s: declared twice", path))
			return
		}
	}

	f := FieldRules{Path: path, Type: typ}
	for _, rule := range decl.rules {
		fr, ok := rule.(fieldRule)
		if !ok {
			r.errs = append(r.errs, fmt.Errorf("%s: %s is not a field rule", path, rule))
			continue
		}
		if declaresPattern(fr) && hasPattern(f.Rules) {
			r.errs = append(r.errs, fmt.Errorf("%s: pattern declared twice: %s", path, fr))
			continue
		}
		if err := fr.check(typ); err != nil {
			r.errs = append(r.errs, fmt.Errorf("%s: %w", path, err))
			continue
		}
		f.Rules = append(f.Rules, fr)
	}
	r.fields = append(r.fields, f)
}

func (r *Rules) addItems(spec reflect.Value, decl eachDecl) {
	path, _, ok := locate(spec, reflect.ValueOf(decl.ptr))
	if !ok {
		panic(fmt.Sprintf("schema.Each: %T does not point to a field of %s", decl.ptr, spec.Elem().Type()))
	}

	r.items = append(r.items, ItemRules{Path: path, Rules: decl.item})
}

// Items returns the rules of slice elements in declaration order.
func (r Rules) Items() []ItemRules { return r.items }

// Fields returns the declared fields in declaration order.
func (r Rules) Fields() []FieldRules { return r.fields }

// CEL returns the object level CEL rules in declaration order.
func (r Rules) CEL() []CELRule { return r.cel }

// Validate reports every rule that does not fit its field.
func (r Rules) Validate() error {
	errs := slices.Clone(r.errs)
	for _, item := range r.items {
		if err := item.Rules.Validate(); err != nil {
			errs = append(errs, fmt.Errorf("%s[]: %w", item.Path, err))
		}
	}

	return errors.Join(errs...)
}

type fieldDecl struct {
	ptr   any
	rules []Rule
}

func (fieldDecl) rule() {}

func (d fieldDecl) String() string {
	names := make([]string, len(d.rules))
	for i, r := range d.rules {
		names[i] = r.String()
	}

	return "Field(" + strings.Join(names, ", ") + ")"
}

// Field attaches rules to the spec field that ptr points to.
func Field[T any](ptr *T, rules ...Rule) Rule {
	if ptr == nil {
		panic("schema.Field: want a non-nil pointer to a field")
	}

	return fieldDecl{ptr: ptr, rules: rules}
}

type eachDecl struct {
	ptr  any
	item Rules
}

func (eachDecl) rule() {}

func (d eachDecl) String() string { return "Each(" + d.item.spec.Name() + ")" }

// Each declares the rules of the elements of the slice field that ptr points to.
func Each[E any](ptr *[]E, rules func(*E) Rules) Rule {
	if ptr == nil {
		panic("schema.Each: want a non-nil pointer to a slice field")
	}

	return eachDecl{ptr: ptr, item: rules(new(E))}
}

func hasPattern(rules []Rule) bool {
	return slices.ContainsFunc(rules, declaresPattern)
}
