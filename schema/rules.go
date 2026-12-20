package schema

import (
	"errors"
	"fmt"
	"math"
	"reflect"
	"regexp"
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

var (
	quantityType = reflect.TypeFor[resource.Quantity]()
	durationType = reflect.TypeFor[metav1.Duration]()
)

type minRule struct{ n float64 }
type maxRule struct{ n float64 }
type inRule struct{ values []any }
type patternRule struct{ re string }
type defaultRule struct{ value any }
type requiredRule struct{}
type immutableRule struct{}
type deprecatedRule struct{ message string }

// CELRule is an object level CEL expression with its failure message.
type CELRule struct {
	Rule    string
	Message string
}

// Min sets the lowest allowed number, the fewest items of a slice or the shortest length of a string.
func Min(n float64) Rule { return minRule{n} }

// Max sets the highest allowed number, the most items of a slice or the longest length of a string.
func Max(n float64) Rule { return maxRule{n} }

// In limits the field to the listed values.
func In(values ...any) Rule { return inRule{values} }

// Pattern requires a string to match the regular expression.
func Pattern(re string) Rule { return patternRule{re} }

// Default sets the value the API server fills in when the field is absent.
func Default(value any) Rule { return defaultRule{value} }

// Required makes the field mandatory.
func Required() Rule { return requiredRule{} }

// Immutable forbids changing the field after creation.
func Immutable() Rule { return immutableRule{} }

// Deprecated marks the field as deprecated. The message goes first in the description of the field.
func Deprecated(message string) Rule { return deprecatedRule{message} }

// CEL adds an object level CEL rule.
func CEL(rule, message string) Rule { return CELRule{Rule: rule, Message: message} }

func (minRule) rule()        {}
func (maxRule) rule()        {}
func (inRule) rule()         {}
func (patternRule) rule()    {}
func (defaultRule) rule()    {}
func (requiredRule) rule()   {}
func (immutableRule) rule()  {}
func (deprecatedRule) rule() {}
func (CELRule) rule()        {}

func (r minRule) String() string        { return fmt.Sprintf("Min(%v)", r.n) }
func (r maxRule) String() string        { return fmt.Sprintf("Max(%v)", r.n) }
func (r patternRule) String() string    { return fmt.Sprintf("Pattern(%q)", r.re) }
func (r defaultRule) String() string    { return fmt.Sprintf("Default(%v)", r.value) }
func (requiredRule) String() string     { return "Required()" }
func (immutableRule) String() string    { return "Immutable()" }
func (r deprecatedRule) String() string { return fmt.Sprintf("Deprecated(%q)", r.message) }
func (r CELRule) String() string        { return fmt.Sprintf("CEL(%q)", r.Rule) }

func (r inRule) String() string {
	parts := make([]string, len(r.values))
	for i, v := range r.values {
		parts[i] = fmt.Sprintf("%v", v)
	}

	return "In(" + strings.Join(parts, ", ") + ")"
}

func (r minRule) check(t reflect.Type) error { return checkBound(r, r.n, t) }
func (r maxRule) check(t reflect.Type) error { return checkBound(r, r.n, t) }

func (r patternRule) check(t reflect.Type) error {
	if base(t).Kind() != reflect.String {
		return fmt.Errorf("%s needs a string, field is %s", r, t)
	}
	if _, err := regexp.Compile(r.re); err != nil {
		return fmt.Errorf("%s is not a valid regular expression: %w", r, err)
	}

	return nil
}

func (r inRule) check(t reflect.Type) error {
	for _, v := range r.values {
		if err := fits(v, t); err != nil {
			return fmt.Errorf("%s: %w", r, err)
		}
	}

	return nil
}

func (r defaultRule) check(t reflect.Type) error {
	if err := fits(r.value, t); err != nil {
		return fmt.Errorf("%s: %w", r, err)
	}

	return nil
}

func (requiredRule) check(reflect.Type) error  { return nil }
func (immutableRule) check(reflect.Type) error { return nil }

func (r deprecatedRule) check(reflect.Type) error {
	if strings.TrimSpace(r.message) == "" {
		return errors.New("Deprecated needs a message that says what to use instead")
	}

	return nil
}

func checkBound(r Rule, n float64, t reflect.Type) error {
	switch k := base(t).Kind(); {
	case isNumber(k):
		return nil
	case k == reflect.Slice || k == reflect.String:
		if math.IsNaN(n) || math.IsInf(n, 0) || n < 0 || n != float64(int64(n)) {
			return fmt.Errorf("%s needs a non-negative integer for %s", r, t)
		}

		return nil
	default:
		return fmt.Errorf("%s needs a number, a slice or a string, field is %s", r, t)
	}
}

func base(t reflect.Type) reflect.Type {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}

	return t
}

func isNumber(k reflect.Kind) bool {
	return k >= reflect.Int && k <= reflect.Float64 && k != reflect.Uintptr
}

func fits(v any, t reflect.Type) error {
	t = base(t)
	val := reflect.ValueOf(v)
	if !val.IsValid() {
		return fmt.Errorf("value is nil")
	}

	switch {
	case t == quantityType && val.Kind() == reflect.String:
		if _, err := resource.ParseQuantity(val.String()); err != nil {
			return fmt.Errorf("%q is not a quantity: %w", val.String(), err)
		}

		return nil
	case t == durationType && val.Kind() == reflect.String:
		if _, err := time.ParseDuration(val.String()); err != nil {
			return fmt.Errorf("%q is not a duration: %w", val.String(), err)
		}

		return nil
	case t.Kind() == reflect.String && val.Kind() == reflect.String,
		t.Kind() == reflect.Bool && val.Kind() == reflect.Bool:
		return nil
	case isNumber(t.Kind()) && isNumber(val.Kind()):
		return numberFits(val, t)
	case t.Kind() == reflect.Slice && val.Kind() == reflect.Slice:
		return sliceFits(val, t)
	case t.Kind() == reflect.Struct && val.Kind() == reflect.Map && val.Len() == 0:
		return nil
	case t.Kind() == reflect.Map && val.Kind() == reflect.Map:
		return mapFits(val, t)
	}

	return fmt.Errorf("%T does not fit a field of type %s", v, t)
}

func mapFits(val reflect.Value, t reflect.Type) error {
	if val.Type().Key().Kind() != t.Key().Kind() {
		return fmt.Errorf("%s does not fit a field of type %s", val.Type(), t)
	}
	for _, key := range val.MapKeys() {
		if err := fits(val.MapIndex(key).Interface(), t.Elem()); err != nil {
			return fmt.Errorf("key %v: %w", key, err)
		}
	}

	return nil
}

func sliceFits(val reflect.Value, t reflect.Type) error {
	for i := range val.Len() {
		if err := fits(val.Index(i).Interface(), t.Elem()); err != nil {
			return fmt.Errorf("item %d: %w", i, err)
		}
	}

	return nil
}

func numberFits(val reflect.Value, t reflect.Type) error {
	f := toFloat(val)
	switch {
	case t.Kind() >= reflect.Int && t.Kind() <= reflect.Int64:
		if f != float64(int64(f)) || reflect.New(t).Elem().OverflowInt(int64(f)) {
			return fmt.Errorf("%v does not fit %s", f, t)
		}
	case t.Kind() >= reflect.Uint && t.Kind() <= reflect.Uint64:
		if f < 0 || f != float64(uint64(f)) || reflect.New(t).Elem().OverflowUint(uint64(f)) {
			return fmt.Errorf("%v does not fit %s", f, t)
		}
	}

	return nil
}

func toFloat(v reflect.Value) float64 {
	switch {
	case v.CanInt():
		return float64(v.Int())
	case v.CanUint():
		return float64(v.Uint())
	}

	return v.Float()
}
