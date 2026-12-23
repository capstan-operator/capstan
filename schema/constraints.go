package schema

import (
	"reflect"
	"time"
)

// Constraints are the rules of one field in a form a schema writer can read.
type Constraints struct {
	Min        *float64
	Max        *float64
	In         []any
	Pattern    string
	Default    any
	HasDefault bool
	Required   bool
	Immutable  bool
	Deprecated string
}

// Constraints folds the rules of the field into one value.
func (f FieldRules) Constraints() Constraints {
	var c Constraints
	for _, rule := range f.Rules {
		switch r := rule.(type) {
		case minRule:
			c.Min = &r.n
		case maxRule:
			c.Max = &r.n
		case inRule:
			c.In = canonicalValues(f.Type, r.values)
		case patternRule:
			c.Pattern = r.re
		case SemverRule:
			c.Pattern = r.pattern()
		case defaultRule:
			c.Default, c.HasDefault = canonicalDefault(f.Type, r.value), true
		case requiredRule:
			c.Required = true
		case immutableRule:
			c.Immutable = true
		case deprecatedRule:
			c.Deprecated = r.message
		}
	}

	return c
}

func canonicalValues(t reflect.Type, values []any) []any {
	out := make([]any, len(values))
	for i, v := range values {
		out[i] = canonicalDefault(t, v)
	}

	return out
}

func canonicalDefault(t reflect.Type, value any) any {
	text, ok := value.(string)
	if !ok || t == nil || base(t) != durationType {
		return value
	}
	d, err := time.ParseDuration(text)
	if err != nil {
		return value
	}

	return d.String()
}
