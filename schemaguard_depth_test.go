package operator

import (
	"fmt"
	"testing"

	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"

	"github.com/capstan-operator/capstan/internal/crdprops"
)

type levelField struct {
	name  string
	value string
}

func defaulted(raw string) apiextensionsv1.JSONSchemaProps {
	return apiextensionsv1.JSONSchemaProps{Type: "string", Default: &apiextensionsv1.JSON{Raw: []byte(raw)}}
}

func nested(depth int, fields map[int][]levelField, wrap func(apiextensionsv1.JSONSchemaProps) apiextensionsv1.JSONSchemaProps) apiextensionsv1.JSONSchemaProps {
	var inner *apiextensionsv1.JSONSchemaProps
	for level := depth; level >= 1; level-- {
		props := map[string]apiextensionsv1.JSONSchemaProps{"note": {Type: "string"}}
		for _, f := range fields[level] {
			props[f.name] = defaulted(f.value)
		}
		if inner != nil {
			props["inner"] = *inner
		}
		node := apiextensionsv1.JSONSchemaProps{Type: "object", Properties: props}
		if value, err := crdprops.ChildDefaults(node); err == nil {
			node.Default = value
		}
		if level > 1 && wrap != nil {
			node = wrap(node)
		}
		inner = &node
	}

	return *inner
}

func wrapList(item apiextensionsv1.JSONSchemaProps) apiextensionsv1.JSONSchemaProps {
	return apiextensionsv1.JSONSchemaProps{Type: "array", Items: &apiextensionsv1.JSONSchemaPropsOrArray{Schema: &item}}
}

func wrapMap(value apiextensionsv1.JSONSchemaProps) apiextensionsv1.JSONSchemaProps {
	return apiextensionsv1.JSONSchemaProps{Type: "object", AdditionalProperties: &apiextensionsv1.JSONSchemaPropsOrBool{Allows: true, Schema: &value}}
}

func guardProblems(t *testing.T, released, current apiextensionsv1.JSONSchemaProps) []breakage {
	t.Helper()
	root := releasedRoot(t, settingsDefinition(released))
	got, err := breakingChanges(root, []*apiextensionsv1.CustomResourceDefinition{settingsDefinition(current)})
	if err != nil {
		t.Fatal(err)
	}

	return got
}

var wrappers = map[string]func(apiextensionsv1.JSONSchemaProps) apiextensionsv1.JSONSchemaProps{"struct": nil, "list": wrapList, "map": wrapMap}

type addedFieldRow struct {
	kind                 string
	depth, baseAt, addAt int
}

func (r addedFieldRow) name() string {
	return fmt.Sprintf("%s/depth%d/base%d/add%d", r.kind, r.depth, r.baseAt, r.addAt)
}

func addedFieldRows() []addedFieldRow {
	var rows []addedFieldRow
	for kind := range wrappers {
		for depth := 1; depth <= 3; depth++ {
			for baseAt := 0; baseAt <= depth; baseAt++ {
				for addAt := 1; addAt <= depth; addAt++ {
					rows = append(rows, addedFieldRow{kind, depth, baseAt, addAt})
				}
			}
		}
	}

	return rows
}

func (r addedFieldRow) fixtures() (base, grown map[int][]levelField) {
	base, grown = map[int][]levelField{}, map[int][]levelField{}
	if r.baseAt > 0 {
		base[r.baseAt] = []levelField{{"size", `"10"`}}
		grown[r.baseAt] = []levelField{{"size", `"10"`}}
	}
	grown[r.addAt] = append(grown[r.addAt], levelField{"tier", `"gold"`})

	return base, grown
}

func TestAddingADefaultedFieldAtAnyDepthIsNotABreakingChange(t *testing.T) {
	for _, row := range addedFieldRows() {
		t.Run(row.name(), func(t *testing.T) {
			base, grown := row.fixtures()
			wrap := wrappers[row.kind]

			if got := guardProblems(t, nested(row.depth, base, wrap), nested(row.depth, grown, wrap)); len(got) != 0 {
				t.Fatalf("problems = %v", got)
			}
		})
	}
}

func TestChangingADefaultAtAnyDepthIsStillABreakingChange(t *testing.T) {
	for kind, wrap := range wrappers {
		for depth := 1; depth <= 3; depth++ {
			for at := 1; at <= depth; at++ {
				t.Run(fmt.Sprintf("%s/depth%d/at%d", kind, depth, at), func(t *testing.T) {
					released := map[int][]levelField{at: {{"size", `"10"`}}}
					changed := map[int][]levelField{at: {{"size", `"20"`}}}

					got := guardProblems(t, nested(depth, released, wrap), nested(depth, changed, wrap))

					if len(got) == 0 {
						t.Fatal("changed default not reported")
					}
				})
			}
		}
	}
}

func mapOfStructs(props map[string]apiextensionsv1.JSONSchemaProps) apiextensionsv1.JSONSchemaProps {
	value := apiextensionsv1.JSONSchemaProps{Type: "object", Properties: props}

	return apiextensionsv1.JSONSchemaProps{Type: "object", Properties: map[string]apiextensionsv1.JSONSchemaProps{"members": wrapMap(value)}}
}

func TestAddingAnOptionalFieldWithoutDefaultInsideAMapValueIsNotABreakingChange(t *testing.T) {
	released := mapOfStructs(map[string]apiextensionsv1.JSONSchemaProps{"note": {Type: "string"}})
	current := mapOfStructs(map[string]apiextensionsv1.JSONSchemaProps{"note": {Type: "string"}, "tier": {Type: "string"}})

	if got := guardProblems(t, released, current); len(got) != 0 {
		t.Fatalf("problems = %v", got)
	}
}

func TestBreakingChangesInsideAMapValueAreStillReported(t *testing.T) {
	base := map[string]apiextensionsv1.JSONSchemaProps{"note": {Type: "string"}, "tier": defaulted(`"gold"`)}
	cases := map[string]map[string]apiextensionsv1.JSONSchemaProps{
		"removed field":   {"note": {Type: "string"}},
		"type change":     {"note": {Type: "integer"}, "tier": defaulted(`"gold"`)},
		"default changed": {"note": {Type: "string"}, "tier": defaulted(`"silver"`)},
	}
	for name, props := range cases {
		t.Run(name, func(t *testing.T) {
			if got := guardProblems(t, mapOfStructs(base), mapOfStructs(props)); len(got) == 0 {
				t.Fatal("breaking change not reported")
			}
		})
	}
}
