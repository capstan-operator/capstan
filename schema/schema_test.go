package schema_test

import (
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/capstan-operator/capstan/schema"
)

type storage struct {
	Size string `json:"size"`
}

type base struct {
	Region string `json:"region"`
}

type spec struct {
	base     `json:",inline"`
	Replicas int32             `json:"replicas"`
	Name     string            `json:"name,omitempty"`
	Label    *string           `json:"label,omitempty"`
	Ratio    *float64          `json:"ratio"`
	Storage  storage           `json:"storage"`
	Skipped  string            `json:"-"`
	Tags     []string          `json:"tags"`
	Size     resource.Quantity `json:"size,omitzero"`
	Disks    []disk            `json:"disks"`
	Wait     metav1.Duration   `json:"wait,omitzero"`
	Labels   map[string]string `json:"labels,omitempty"`
}

type disk struct {
	Name string `json:"name"`
	Kind string `json:"kind"`
	Tags []tag  `json:"tags"`
}

type tag struct {
	Key string `json:"key"`
}

func paths(r schema.Rules) []string {
	var out []string
	for _, f := range r.Fields() {
		out = append(out, f.Path)
	}

	return out
}

func TestFieldPointersMapToTheirJSONPaths(t *testing.T) {
	s := &spec{}

	rules := schema.For(s,
		schema.Field(&s.Replicas, schema.Min(0)),
		schema.Field(&s.Name, schema.Pattern("^a")),
		schema.Field(&s.Storage.Size, schema.Required()),
		schema.Field(&s.Storage, schema.Immutable()),
		schema.Field(&s.Region, schema.Required()),
		schema.Field(&s.Ratio, schema.Max(1)),
	)

	got := strings.Join(paths(rules), " ")
	want := "replicas name storage.size storage region ratio"
	if got != want {
		t.Fatalf("paths = %q, want %q", got, want)
	}
	if err := rules.Validate(); err != nil {
		t.Fatalf("Validate() = %v", err)
	}
}

func TestAPointerOutsideTheSpecPanicsNamingTheSpec(t *testing.T) {
	s := &spec{}
	other := &spec{}

	defer func() {
		msg, _ := recover().(string)
		if !strings.Contains(msg, "does not point to a field of schema_test.spec") {
			t.Fatalf("panic = %q", msg)
		}
	}()

	schema.For(s, schema.Field(&other.Replicas, schema.Min(0)))
}

func TestFieldRejectsANilPointer(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("want a panic")
		}
	}()

	schema.Field[int32](nil)
}

func TestAPointerToACopyPanics(t *testing.T) {
	s := &spec{}
	n := s.Replicas

	defer func() {
		if recover() == nil {
			t.Fatal("want a panic")
		}
	}()

	schema.For(s, schema.Field(&n, schema.Min(0)))
}

func TestForRejectsANonPointerSpec(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("want a panic")
		}
	}()

	schema.For(spec{})
}

func TestRulesThatDoNotFitTheFieldTypeFailValidate(t *testing.T) {
	tests := map[string]struct {
		rule schema.Rule
		in   func(*spec, schema.Rule) schema.Rule
		want string
	}{
		"min negative on a string": {
			schema.Min(-1), func(s *spec, r schema.Rule) schema.Rule { return schema.Field(&s.Name, r) }, "Min(-1) needs a non-negative integer",
		},
		"max fraction on a string": {
			schema.Max(1.5), func(s *spec, r schema.Rule) schema.Rule { return schema.Field(&s.Label, r) }, "Max(1.5) needs a non-negative integer",
		},
		"min negative on a slice": {
			schema.Min(-1), func(s *spec, r schema.Rule) schema.Rule { return schema.Field(&s.Tags, r) }, "Min(-1) needs a non-negative integer",
		},
		"max fraction on a slice": {
			schema.Max(2.5), func(s *spec, r schema.Rule) schema.Rule { return schema.Field(&s.Tags, r) }, "Max(2.5) needs a non-negative integer",
		},
		"max on a struct": {
			schema.Max(1), func(s *spec, r schema.Rule) schema.Rule { return schema.Field(&s.Storage, r) }, "Max(1) needs a number, a slice or a string",
		},
		"pattern that does not compile":   {schema.Pattern("(a"), func(s *spec, r schema.Rule) schema.Rule { return schema.Field(&s.Name, r) }, "not a valid regular expression"},
		"pattern on a number":             {schema.Pattern("x"), func(s *spec, r schema.Rule) schema.Rule { return schema.Field(&s.Replicas, r) }, "Pattern(\"x\") needs a string"},
		"default of wrong kind":           {schema.Default("a"), func(s *spec, r schema.Rule) schema.Rule { return schema.Field(&s.Replicas, r) }, "does not fit a field of type int32"},
		"default overflows":               {schema.Default(1 << 40), func(s *spec, r schema.Rule) schema.Rule { return schema.Field(&s.Replicas, r) }, "does not fit int32"},
		"default fraction on int":         {schema.Default(1.5), func(s *spec, r schema.Rule) schema.Rule { return schema.Field(&s.Replicas, r) }, "does not fit int32"},
		"in with a wrong value":           {schema.In("a", 2), func(s *spec, r schema.Rule) schema.Rule { return schema.Field(&s.Name, r) }, "does not fit a field of type string"},
		"default that is not a quantity":  {schema.Default("ten"), func(s *spec, r schema.Rule) schema.Rule { return schema.Field(&s.Size, r) }, "not a quantity"},
		"default that is not a duration":  {schema.Default("soon"), func(s *spec, r schema.Rule) schema.Rule { return schema.Field(&s.Wait, r) }, "not a duration"},
		"nil default":                     {schema.Default(nil), func(s *spec, r schema.Rule) schema.Rule { return schema.Field(&s.Name, r) }, "value is nil"},
		"slice item of wrong kind":        {schema.Default([]int{1}), func(s *spec, r schema.Rule) schema.Rule { return schema.Field(&s.Tags, r) }, "item 0"},
		"map with values of another kind": {schema.Default(map[string]int{"a": 1}), func(s *spec, r schema.Rule) schema.Rule { return schema.Field(&s.Labels, r) }, "int does not fit a field of type string"},
		"map with keys of another kind":   {schema.Default(map[int]string{1: "a"}), func(s *spec, r schema.Rule) schema.Rule { return schema.Field(&s.Labels, r) }, "map[int]string does not fit a field of type map[string]string"},
		"string on a map":                 {schema.Default("a"), func(s *spec, r schema.Rule) schema.Rule { return schema.Field(&s.Labels, r) }, "does not fit a field of type map[string]string"},
		"struct with a filled map":        {schema.Default(map[string]any{"size": "1"}), func(s *spec, r schema.Rule) schema.Rule { return schema.Field(&s.Storage, r) }, "does not fit a field of type schema_test.storage"},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			s := &spec{}
			rules := schema.For(s, tt.in(s, tt.rule))

			err := rules.Validate()
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("Validate() = %v, want it to contain %q", err, tt.want)
			}
		})
	}
}

func TestASliceTakesAListAndAStructTakesAnEmptyObjectAsDefault(t *testing.T) {
	s := &spec{}

	rules := schema.For(s,
		schema.Field(&s.Tags, schema.Default([]string{"a", "b"})),
		schema.Field(&s.Storage, schema.Default(map[string]any{})),
	)

	if err := rules.Validate(); err != nil {
		t.Fatalf("Validate() = %v", err)
	}
}

func TestAQuantityFieldTakesAQuantityStringAsDefault(t *testing.T) {
	s := &spec{}

	rules := schema.For(s, schema.Field(&s.Size, schema.Default("10Gi")))

	if err := rules.Validate(); err != nil {
		t.Fatalf("Validate() = %v", err)
	}
}

func TestRulesThatFitPassValidate(t *testing.T) {
	s := &spec{}

	rules := schema.For(s,
		schema.Field(&s.Replicas, schema.Min(0), schema.Max(10), schema.Default(1), schema.In(1, 2, 3)),
		schema.Field(&s.Name, schema.Pattern("^[a-z]+$"), schema.Default("x"), schema.In("x", "y")),
		schema.Field(&s.Ratio, schema.Default(0.5)),
		schema.Field(&s.Labels, schema.Default(map[string]string{"tier": "gold"})),
		schema.CEL("self.replicas >= 0", "replicas must not be negative"),
	)

	if err := rules.Validate(); err != nil {
		t.Fatalf("Validate() = %v", err)
	}
	if got := rules.CEL(); len(got) != 1 || got[0].Message != "replicas must not be negative" {
		t.Fatalf("CEL() = %v", got)
	}
	if got := rules.Fields()[0].Rules; len(got) != 4 || got[0].String() != "Min(0)" {
		t.Fatalf("rules = %v", got)
	}
}

func TestAFieldRuleOutsideFieldFailsValidate(t *testing.T) {
	s := &spec{}

	err := schema.For(s, schema.Min(1)).Validate()

	if err == nil || !strings.Contains(err.Error(), "Min(1) must be wrapped in schema.Field") {
		t.Fatalf("Validate() = %v", err)
	}
}

func TestDeclaringAFieldTwiceFailsValidate(t *testing.T) {
	s := &spec{}

	err := schema.For(s,
		schema.Field(&s.Name, schema.Required()),
		schema.Field(&s.Name, schema.Immutable()),
	).Validate()

	if err == nil || !strings.Contains(err.Error(), "name: declared twice") {
		t.Fatalf("Validate() = %v", err)
	}
}

func TestValidateReportsEveryMismatch(t *testing.T) {
	s := &spec{}

	err := schema.For(s,
		schema.Field(&s.Name, schema.Min(-1)),
		schema.Field(&s.Replicas, schema.Pattern("x")),
	).Validate()

	if err == nil || !strings.Contains(err.Error(), "name:") || !strings.Contains(err.Error(), "replicas:") {
		t.Fatalf("Validate() = %v", err)
	}
}

func TestEachCollectsTheRulesOfTheItemsUnderThePathOfTheSlice(t *testing.T) {
	s := &spec{}

	rules := schema.For(s,
		schema.Field(&s.Disks, schema.Min(1), schema.Max(5)),
		schema.Each(&s.Disks, func(d *disk) schema.Rules {
			return schema.For(d,
				schema.Field(&d.Kind, schema.In("ssd", "hdd")),
				schema.CEL("self.name != ''", "name is required"),
			)
		}),
	)

	if err := rules.Validate(); err != nil {
		t.Fatalf("Validate() = %v", err)
	}
	items := rules.Items()
	if len(items) != 1 || items[0].Path != "disks" {
		t.Fatalf("Items() = %+v", items)
	}
	if got := strings.Join(paths(items[0].Rules), " "); got != "kind" {
		t.Fatalf("item paths = %q", got)
	}
	if got := items[0].Rules.CEL(); len(got) != 1 || got[0].Message != "name is required" {
		t.Fatalf("item CEL = %v", got)
	}
}

func TestARuleThatDoesNotFitAnItemFieldFailsValidateNamingTheSlice(t *testing.T) {
	s := &spec{}

	err := schema.For(s, schema.Each(&s.Disks, func(d *disk) schema.Rules {
		return schema.For(d, schema.Field(&d.Kind, schema.Min(-1)))
	})).Validate()

	if err == nil || !strings.Contains(err.Error(), "disks[]: kind: Min(-1) needs a non-negative integer") {
		t.Fatalf("Validate() = %v", err)
	}
}

func TestEachNestsInsideEach(t *testing.T) {
	s := &spec{}

	rules := schema.For(s, schema.Each(&s.Disks, func(d *disk) schema.Rules {
		return schema.For(d, schema.Each(&d.Tags, func(g *tag) schema.Rules {
			return schema.For(g, schema.Field(&g.Key, schema.Pattern("^k")))
		}))
	}))

	inner := rules.Items()[0].Rules.Items()
	if err := rules.Validate(); err != nil || len(inner) != 1 || inner[0].Path != "tags" {
		t.Fatalf("Validate() = %v, inner = %+v", err, inner)
	}
}

func TestEachOnAFieldOutsideTheSpecPanics(t *testing.T) {
	s := &spec{}
	other := &spec{}

	defer func() {
		msg, _ := recover().(string)
		if !strings.Contains(msg, "schema.Each: ") {
			t.Fatalf("panic = %q", msg)
		}
	}()

	schema.For(s, schema.Each(&other.Disks, func(d *disk) schema.Rules { return schema.For(d) }))
}

func TestMinAndMaxFitAStringAndStringPointer(t *testing.T) {
	s := &spec{}

	err := schema.For(s,
		schema.Field(&s.Name, schema.Min(3), schema.Max(63)),
		schema.Field(&s.Label, schema.Min(0), schema.Max(16)),
	).Validate()

	if err != nil {
		t.Fatalf("Validate() = %v", err)
	}
}

func TestADurationDefaultIsWrittenInTheFormGoMarshalsSoARoundTripChangesNothing(t *testing.T) {
	s := &spec{}
	rules := schema.For(s, schema.Field(&s.Wait, schema.Default("1h")))

	got := rules.Fields()[0].Constraints().Default

	if got != "1h0m0s" {
		t.Fatalf("Default = %v, want 1h0m0s", got)
	}
}

func TestADurationInListIsWrittenInTheFormGoMarshalsSoItMatchesTheDefault(t *testing.T) {
	s := &spec{}
	rules := schema.For(s, schema.Field(&s.Wait, schema.In("1h", "2h"), schema.Default("1h")))

	c := rules.Fields()[0].Constraints()

	if len(c.In) != 2 || c.In[0] != "1h0m0s" || c.In[1] != "2h0m0s" || c.Default != "1h0m0s" {
		t.Fatalf("In = %v, Default = %v", c.In, c.Default)
	}
}
