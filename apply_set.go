package operator

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/api/resource"
	"sigs.k8s.io/yaml"

	"github.com/capstan-operator/capstan/internal/diag"
)

type pathStep struct {
	key     string
	index   int
	isIndex bool
}

func parsePath(path string) ([]pathStep, error) {
	var steps []pathStep
	for rest := path; rest != ""; {
		switch rest[0] {
		case '[':
			end := strings.IndexByte(rest, ']')
			if end < 0 {
				return nil, fmt.Errorf("%q has a [ without a ]", path)
			}
			i, err := strconv.Atoi(rest[1:end])
			if err != nil || i < 0 {
				return nil, fmt.Errorf("%q has the index %q, expected a number such as [0]", path, rest[1:end])
			}
			steps = append(steps, pathStep{index: i, isIndex: true})
			rest = strings.TrimPrefix(rest[end+1:], ".")
		default:
			end := strings.IndexAny(rest, ".[")
			if end < 0 {
				end = len(rest)
			}
			if end == 0 {
				return nil, fmt.Errorf("%q has an empty name", path)
			}
			steps = append(steps, pathStep{key: rest[:end]})
			rest = strings.TrimPrefix(rest[end:], ".")
		}
	}
	if len(steps) == 0 {
		return nil, fmt.Errorf("the path is empty")
	}

	return steps, nil
}

func (s pathStep) String() string {
	if s.isIndex {
		return "[" + strconv.Itoa(s.index) + "]"
	}

	return s.key
}

func joinPath(steps []pathStep) string {
	var b strings.Builder
	for i, s := range steps {
		if i > 0 && !s.isIndex {
			b.WriteByte('.')
		}
		b.WriteString(s.String())
	}

	return b.String()
}

type setter struct {
	spec  *node
	obj   map[string]any
	given map[string]bool
}

func newSetter(spec *node, obj map[string]any) *setter {
	return &setter{spec: spec, obj: obj, given: map[string]bool{}}
}

func (s *setter) applyAll(kind string, exprs []string) error {
	for _, expr := range exprs {
		if err := s.apply(expr); err != nil {
			return &diag.Diagnostic{
				Message: fmt.Sprintf("cannot use --set %s", expr),
				Cause:   err,
				Helps:   []string{fmt.Sprintf("run `capstan explain %s` or `capstan apply %s --edit` to see the fields", kind, kind)},
			}
		}
	}

	return nil
}

func (s *setter) apply(expr string) error {
	path, raw, ok := strings.Cut(expr, "=")
	if !ok {
		return fmt.Errorf("expected path=value")
	}
	path = strings.TrimPrefix(strings.TrimSpace(path), "spec.")
	steps, err := parsePath(path)
	if err != nil {
		return err
	}
	assigned, err := assignAt(s.spec, s.obj, steps, 0, raw)
	if err != nil {
		return err
	}
	s.obj, _ = assigned.(map[string]any)
	s.given[joinPath(steps)] = true

	return nil
}

func assignAt(n *node, current any, steps []pathStep, i int, raw string) (any, error) {
	if i == len(steps) {
		return parseValue(n, raw, joinPath(steps))
	}
	step := steps[i]
	trail := joinPath(steps[:i+1])
	switch kind := kindOfNode(n); {
	case kind == kindObject && !step.isIndex:
		child, ok := n.Properties[step.key]
		if !ok {
			return nil, unknownField(n, trail, step.key)
		}

		return assignKey(&child, current, step.key, steps, i, raw)
	case kind == kindMap && !step.isIndex:
		return assignKey(valuesOf(n), current, step.key, steps, i, raw)
	case kind == kindList && step.isIndex:
		list, _ := current.([]any)
		if step.index > len(list) {
			return nil, fmt.Errorf("%s: the list has %d items, so the next index is [%d]", trail, len(list), len(list))
		}
		if step.index == len(list) {
			list = append(list, nil)
		}
		value, err := assignAt(itemsOf(n), list[step.index], steps, i+1, raw)
		if err != nil {
			return nil, err
		}
		list[step.index] = value

		return list, nil
	}

	return nil, fmt.Errorf("%s: %s is not a field here", trail, step)
}

func assignKey(child *node, current any, key string, steps []pathStep, i int, raw string) (any, error) {
	m, _ := current.(map[string]any)
	if m == nil {
		m = map[string]any{}
	}
	value, err := assignAt(child, m[key], steps, i+1, raw)
	if err != nil {
		return nil, err
	}
	m[key] = value

	return m, nil
}

func unknownField(parent *node, trail, name string) error {
	names := propertyNames(parent)
	closest := slices.IndexFunc(names, func(n string) bool {
		return strings.EqualFold(n, name) || strings.HasPrefix(n, name) || strings.HasPrefix(name, n)
	})
	if closest >= 0 {
		return fmt.Errorf("unknown field %s, did you mean %s", trail, names[closest])
	}

	return fmt.Errorf("unknown field %s, the fields here are %s", trail, strings.Join(names, ", "))
}

func parseValue(n *node, raw, path string) (any, error) {
	switch kind := kindOfNode(n); kind {
	case kindString:
		return raw, nil
	case kindInteger:
		v, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("%s: %q is not an integer", path, raw)
		}

		return v, nil
	case kindNumber:
		v, err := strconv.ParseFloat(raw, 64)
		if err != nil {
			return nil, fmt.Errorf("%s: %q is not a number", path, raw)
		}

		return v, nil
	case kindBoolean:
		v, err := strconv.ParseBool(raw)
		if err != nil {
			return nil, fmt.Errorf("%s: %q is not true or false", path, raw)
		}

		return v, nil
	case kindQuantity, kindDuration, kindIntOrString:
		return parseText(kind, raw, path)
	case kindList:
		return parseList(n, raw, path)
	}

	var v any
	if err := yaml.Unmarshal([]byte(raw), &v); err != nil {
		return nil, fmt.Errorf("%s: %q is not valid YAML: %w", path, raw, err)
	}

	return v, nil
}

func parseText(kind nodeKind, raw, path string) (any, error) {
	switch kind {
	case kindQuantity:
		if _, err := resource.ParseQuantity(raw); err != nil {
			return nil, fmt.Errorf("%s: %q is not a quantity such as 500m or 20Gi", path, raw)
		}
	case kindDuration:
		if _, err := time.ParseDuration(raw); err != nil {
			return nil, fmt.Errorf("%s: %q is not a duration such as 30s or 5m", path, raw)
		}
	default:
		if v, err := strconv.ParseInt(raw, 10, 64); err == nil {
			return v, nil
		}
	}

	return raw, nil
}

func parseList(n *node, raw, path string) (any, error) {
	items := itemsOf(n)
	if !kindOfNode(items).scalar() {
		var v any
		if err := yaml.Unmarshal([]byte(raw), &v); err != nil {
			return nil, fmt.Errorf("%s: %q is not valid YAML: %w", path, raw, err)
		}

		return v, nil
	}
	list := []any{}
	if raw == "" {
		return list, nil
	}
	for part := range strings.SplitSeq(raw, ",") {
		v, err := parseValue(items, strings.TrimSpace(part), path)
		if err != nil {
			return nil, err
		}
		list = append(list, v)
	}

	return list, nil
}
