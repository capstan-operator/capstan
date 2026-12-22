package operator

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/version"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

type conversionLink struct {
	older, newer reflect.Type
	up           func(in, out client.Object)
	down         func(in, out client.Object)
}

// Conversion links two versions of a kind. Converts makes one, and Options.Conversions lists it.
type Conversion struct{ link conversionLink }

// Converts links an older version of a kind to a newer one, and keeps what the older one cannot hold in an annotation.
func Converts[Old, New any, POld interface {
	*Old
	client.Object
}, PNew interface {
	*New
	client.Object
}](up func(in *Old, out *New), down func(in *New, out *Old)) Conversion {
	return Conversion{link: conversionLink{
		older: reflect.TypeFor[POld](),
		newer: reflect.TypeFor[PNew](),
		up:    func(in, out client.Object) { up(in.(POld), out.(PNew)) },
		down:  func(in, out client.Object) { down(in.(PNew), out.(POld)) },
	}}
}

// GroupVersionOf returns the group version that obj has in opts.Resources.
func GroupVersionOf(opts Options, obj client.Object) (schema.GroupVersion, bool) {
	return opts.mustKinds().groupVersionOf(obj)
}

func (s *kindSet) groupVersionOf(obj client.Object) (schema.GroupVersion, bool) {
	for _, t := range s.custom {
		if reflect.TypeOf(t.Object) == reflect.TypeOf(obj) {
			return t.GroupVersion, true
		}
	}

	return schema.GroupVersion{}, false
}

func (s *kindSet) typeOf(gvk schema.GroupVersionKind) (reflect.Type, bool) {
	for _, t := range s.custom {
		if t.GroupVersion.WithKind(reflect.TypeOf(t.Object).Elem().Name()) == gvk {
			return reflect.TypeOf(t.Object), true
		}
	}

	return nil, false
}

type conversionStep struct {
	to   reflect.Type
	link conversionLink
	up   bool
}

func (s conversionStep) convert() func(in, out client.Object) {
	if s.up {
		return s.link.up
	}

	return s.link.down
}

func (s *kindSet) conversionPath(from, to reflect.Type) ([]conversionStep, bool) {
	links := s.links
	type node struct {
		typ  reflect.Type
		path []conversionStep
	}
	seen := map[reflect.Type]bool{from: true}
	queue := []node{{typ: from}}
	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		if current.typ == to {
			return current.path, true
		}
		for _, l := range links {
			var step conversionStep
			switch current.typ {
			case l.older:
				step = conversionStep{to: l.newer, link: l, up: true}
			case l.newer:
				step = conversionStep{to: l.older, link: l}
			default:
				continue
			}
			if seen[step.to] {
				continue
			}
			seen[step.to] = true
			queue = append(queue, node{typ: step.to, path: append(slices.Clone(current.path), step)})
		}
	}

	return nil, false
}

// ConvertTo returns obj in the version gv of its kind, the way the conversion webhook does.
func ConvertTo(opts Options, obj client.Object, gv schema.GroupVersion) (client.Object, error) {
	return convertTo(opts.mustKinds(), obj, gv)
}

func convertTo(set *kindSet, obj client.Object, gv schema.GroupVersion) (client.Object, error) {
	from, ok := set.groupVersionOf(obj)
	if !ok {
		return nil, fmt.Errorf("%T is not a registered resource", obj)
	}
	kind := reflect.TypeOf(obj).Elem().Name()
	target, ok := set.typeOf(gv.WithKind(kind))
	if !ok {
		return nil, fmt.Errorf("%s %s is not registered", gv, kind)
	}
	steps, ok := set.conversionPath(reflect.TypeOf(obj), target)
	if !ok {
		return nil, fmt.Errorf("no conversion from %s to %s of %s: add operator.Converts to Conversions in bootstrap", from, gv, kind)
	}

	current := obj
	for _, step := range steps {
		out := reflect.New(step.to.Elem()).Interface().(client.Object)
		if err := convertStep(set, current, out, step); err != nil {
			return nil, err
		}
		current = out
	}
	if len(steps) == 0 {
		current = obj.DeepCopyObject().(client.Object)
	}
	current.GetObjectKind().SetGroupVersionKind(gv.WithKind(kind))

	return current, nil
}

// LostFieldsAnnotation is the annotation where a conversion keeps the fields that the other version cannot hold.
func LostFieldsAnnotation(opts Options, obj client.Object) string {
	return lostFieldsKey(opts.mustKinds(), obj)
}

func lostFieldsKey(set *kindSet, obj client.Object) string {
	gv, _ := set.groupVersionOf(obj)

	return "conversion." + gv.Group + "/lost-fields"
}

func convertStep(set *kindSet, in, out client.Object, step conversionStep) error {
	raw, err := json.Marshal(in)
	if err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return err
	}
	delete(fields, "apiVersion")
	delete(fields, "kind")

	key := lostFieldsKey(set, in)
	kept, err := keptFields(in, key)
	if err != nil {
		return err
	}
	lost := map[string]json.RawMessage{}
	transfer(fields, reflect.ValueOf(out).Elem(), "", lost)
	if step.up {
		if err := restoreFields(in, out, kept); err != nil {
			return err
		}
	}
	step.convert()(in, out)
	if !step.up {
		for path, raw := range lost {
			if isSpecPath(path) {
				kept[path] = raw
			}
		}
	}

	return storeFields(out, key, kept)
}

func keptFields(obj client.Object, key string) (map[string]json.RawMessage, error) {
	kept := map[string]json.RawMessage{}
	text, ok := obj.GetAnnotations()[key]
	if !ok {
		return kept, nil
	}
	if err := json.Unmarshal([]byte(text), &kept); err != nil {
		return nil, fmt.Errorf("annotation %s: %w", key, err)
	}
	if kept == nil {
		kept = map[string]json.RawMessage{}
	}

	return kept, nil
}

func storeFields(out client.Object, key string, kept map[string]json.RawMessage) error {
	annotations := maps.Clone(out.GetAnnotations())
	delete(annotations, key)
	if len(kept) > 0 {
		data, err := json.Marshal(kept)
		if err != nil {
			return err
		}
		if annotations == nil {
			annotations = map[string]string{}
		}
		annotations[key] = string(data)
	}
	if len(annotations) == 0 {
		annotations = nil
	}
	out.SetAnnotations(annotations)

	return nil
}

func isSpecPath(path string) bool {
	return strings.HasPrefix(path, "spec.")
}

func restoreFields(in, out client.Object, kept map[string]json.RawMessage) error {
	value := reflect.ValueOf(out).Elem()
	source := reflect.TypeOf(in).Elem()
	for _, path := range slices.Sorted(maps.Keys(kept)) {
		segments := strings.Split(path, ".")
		if !isSpecPath(path) || hasPath(source, segments) {
			delete(kept, path)
			continue
		}
		if !hasPath(value.Type(), segments) {
			continue
		}
		nested, err := nestedFields(strings.Split(path, "."), kept[path])
		if err != nil {
			return err
		}
		transfer(nested, value, "", map[string]json.RawMessage{})
		delete(kept, path)
	}

	return nil
}

func nestedFields(path []string, value json.RawMessage) (map[string]json.RawMessage, error) {
	if len(path) == 1 {
		return map[string]json.RawMessage{path[0]: value}, nil
	}
	inner, err := nestedFields(path[1:], value)
	if err != nil {
		return nil, err
	}
	data, err := json.Marshal(inner)
	if err != nil {
		return nil, err
	}

	return map[string]json.RawMessage{path[0]: data}, nil
}

var unmarshalerType = reflect.TypeFor[json.Unmarshaler]()

func isLeaf(t reflect.Type) bool {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}

	return t.Kind() != reflect.Struct || reflect.PointerTo(t).Implements(unmarshalerType)
}

func jsonFields(t reflect.Type) map[string][]int {
	out := map[string][]int{}
	for sf := range t.Fields() {
		name, opts, _ := strings.Cut(sf.Tag.Get("json"), ",")
		if name == "-" && opts == "" {
			continue
		}
		if inner, ok := inlinedStruct(sf, name, opts); ok {
			for key, index := range jsonFields(inner) {
				if _, taken := out[key]; !taken {
					out[key] = append([]int{sf.Index[0]}, index...)
				}
			}
			continue
		}
		if !sf.IsExported() {
			continue
		}
		if name == "" {
			name = sf.Name
		}
		out[name] = sf.Index
	}

	return out
}

func inlinedStruct(sf reflect.StructField, name, opts string) (reflect.Type, bool) {
	inner := sf.Type
	if inner.Kind() == reflect.Pointer {
		inner = inner.Elem()
	}
	if inner.Kind() != reflect.Struct || opts != "inline" && (!sf.Anonymous || name != "") {
		return nil, false
	}
	if !sf.IsExported() && (!sf.Anonymous || sf.Type.Kind() == reflect.Pointer) {
		return nil, false
	}

	return inner, true
}

func hasPath(t reflect.Type, path []string) bool {
	index, ok := jsonFields(t)[path[0]]
	if !ok {
		return false
	}
	if len(path) == 1 {
		return true
	}
	field := t.FieldByIndex(index).Type
	for field.Kind() == reflect.Pointer {
		field = field.Elem()
	}

	return !isLeaf(field) && hasPath(field, path[1:])
}

func transfer(fields map[string]json.RawMessage, out reflect.Value, prefix string, lost map[string]json.RawMessage) {
	known := jsonFields(out.Type())
	for key, raw := range fields {
		path := prefix + key
		index, ok := known[key]
		if !ok {
			lost[path] = raw
			continue
		}
		field := allocatedField(out, index)
		if !field.CanSet() {
			continue
		}
		if !isLeaf(field.Type()) {
			transferNested(raw, field, path, lost)
			continue
		}
		copyLeaf(raw, field)
	}
}

func allocatedField(v reflect.Value, index []int) reflect.Value {
	for i, x := range index {
		if i > 0 && v.Kind() == reflect.Pointer {
			if v.IsNil() {
				v.Set(reflect.New(v.Type().Elem()))
			}
			v = v.Elem()
		}
		v = v.Field(x)
	}

	return v
}

func transferNested(raw json.RawMessage, field reflect.Value, path string, lost map[string]json.RawMessage) {
	var nested map[string]json.RawMessage
	if json.Unmarshal(raw, &nested) != nil || nested == nil {
		return
	}
	target := field
	if target.Kind() == reflect.Pointer {
		if target.IsNil() {
			target.Set(reflect.New(target.Type().Elem()))
		}
		target = target.Elem()
	}
	transfer(nested, target, path+".", lost)
}

func copyLeaf(raw json.RawMessage, field reflect.Value) {
	err := json.Unmarshal(raw, field.Addr().Interface())
	if err == nil {
		return
	}
	if _, partial := errors.AsType[*json.UnmarshalTypeError](err); !partial {
		field.SetZero()
	}
}

func (s *kindSet) verifyConversions() error {
	byKind := map[schema.GroupKind][]CustomType{}
	for _, t := range s.custom {
		key := schema.GroupKind{Group: t.GroupVersion.Group, Kind: reflect.TypeOf(t.Object).Elem().Name()}
		byKind[key] = append(byKind[key], t)
	}

	errs := s.misdirectedLinks()
	for kind, versions := range byKind {
		if len(versions) < 2 {
			continue
		}
		hub := newestPerKind(versions)[0]
		for _, t := range versions {
			if t.GroupVersion == hub.GroupVersion {
				continue
			}
			_, up := s.conversionPath(reflect.TypeOf(t.Object), reflect.TypeOf(hub.Object))
			_, down := s.conversionPath(reflect.TypeOf(hub.Object), reflect.TypeOf(t.Object))
			if !up || !down {
				errs = append(errs, fmt.Errorf("%s %s has no conversion to %s: add operator.Converts(...) to Conversions in bootstrap", kind.Kind, t.GroupVersion.Version, hub.GroupVersion.Version))
			}
		}
	}
	slices.SortFunc(errs, func(a, b error) int { return strings.Compare(a.Error(), b.Error()) })

	return errors.Join(errs...)
}

func (s *kindSet) misdirectedLinks() []error {
	var errs []error
	for _, l := range s.links {
		older, okOld := s.groupVersionOf(reflect.New(l.older.Elem()).Interface().(client.Object))
		newer, okNew := s.groupVersionOf(reflect.New(l.newer.Elem()).Interface().(client.Object))
		if !okOld || !okNew {
			continue
		}
		oldKind, newKind := l.older.Elem().Name(), l.newer.Elem().Name()
		switch {
		case older.Group != newer.Group || oldKind != newKind:
			errs = append(errs, fmt.Errorf("operator.Converts links %s %s and %s %s, which are not versions of one kind: link two versions of the same kind", older, oldKind, newer, newKind))
		case version.CompareKubeAwareVersionStrings(older.Version, newer.Version) >= 0:
			errs = append(errs, fmt.Errorf("operator.Converts links %s to %s of %s, but the first type argument must be the older version: swap the type arguments and the functions", older.Version, newer.Version, oldKind))
		}
	}

	return errs
}
