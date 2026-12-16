package operator

import (
	"context"
	"slices"
	"strings"

	"k8s.io/apimachinery/pkg/util/validation/field"
)

func (f *form) repair(ctx context.Context, spec *node, current map[string]any, failure *field.Error) (map[string]any, error) {
	path := strings.TrimPrefix(strings.TrimPrefix(failure.Field, "spec"), ".")
	var steps []pathStep
	if path != "" {
		var err error
		if steps, err = parsePath(path); err != nil {
			return current, nil
		}
	}
	root := fieldAt{node: spec, required: true}
	fixed, err := f.repairAt(ctx, root, current, steps, failure)
	if err != nil {
		return nil, err
	}
	m, _ := fixed.(map[string]any)
	if m == nil {
		m = map[string]any{}
	}

	return m, nil
}

func (f *form) repairAt(ctx context.Context, at fieldAt, current any, steps []pathStep, failure *field.Error) (any, error) {
	if len(steps) == 0 {
		return f.repairNode(ctx, at, current, failure)
	}
	step := steps[0]
	switch kindOfNode(at.node) {
	case kindObject:
		child, ok := at.node.Properties[step.key]
		if !ok || step.isIndex {
			return current, nil
		}

		return f.repairKey(ctx, at.child(step.key, &child, isRequired(at.node, step.key)), current, step.key, steps[1:], failure)
	case kindMap:
		return f.repairKey(ctx, at.child(step.key, valuesOf(at.node), true), current, step.key, steps[1:], failure)
	case kindList:
		list, _ := current.([]any)
		if !step.isIndex || step.index >= len(list) {
			return current, nil
		}
		fixed, err := f.repairAt(ctx, at.item(step.index), list[step.index], steps[1:], failure)
		if err != nil {
			return nil, err
		}
		list = slices.Clone(list)
		list[step.index] = fixed

		return list, nil
	}

	return current, nil
}

func (f *form) repairKey(ctx context.Context, at fieldAt, current any, key string, rest []pathStep, failure *field.Error) (any, error) {
	m, _ := current.(map[string]any)
	if m == nil {
		m = map[string]any{}
	}
	fixed, err := f.repairAt(ctx, at, m[key], rest, failure)
	if err != nil {
		return nil, err
	}
	if fixed == nil {
		delete(m, key)
	} else {
		m[key] = fixed
	}

	return m, nil
}

func (f *form) repairNode(ctx context.Context, at fieldAt, current any, failure *field.Error) (any, error) {
	if kindOfNode(at.node) == kindObject {
		if names := referencedFields(at.node, failure); len(names) > 0 {
			m, _ := current.(map[string]any)
			if m == nil {
				m = map[string]any{}
			}
			for _, name := range names {
				if err := f.ask(ctx, at, name, m); err != nil {
					return nil, err
				}
			}

			return m, nil
		}
	}
	if !askable(at.node) {
		return current, nil
	}
	value, keep, err := f.value(ctx, at, current)
	if err != nil || !keep {
		return nil, err
	}

	return value, nil
}
