package operator

import (
	"context"
	"fmt"
	"reflect"

	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/manager"
)

type indexKind struct {
	typ     reflect.Type
	name    string
	fn      uintptr
	new     func() client.Object
	extract func(client.Object) []string
}

type indexID struct {
	typ  reflect.Type
	name string
}

func indexesOf(bindings []*Binding) ([]indexKind, error) {
	seen := map[indexID]indexKind{}
	var out []indexKind
	for _, b := range bindings {
		for _, k := range b.indexes {
			id := indexID{k.typ, k.name}
			if prev, ok := seen[id]; ok {
				if prev.fn != k.fn {
					return nil, fmt.Errorf("index %q on %s is declared with two different functions, use one function for every controller", k.name, k.typ.Name())
				}

				continue
			}
			seen[id] = k
			out = append(out, k)
		}
	}

	return out, nil
}

func addIndexes(ctx context.Context, mgr manager.Manager, bindings []*Binding) error {
	indexes, err := indexesOf(bindings)
	if err != nil {
		return err
	}
	for _, k := range indexes {
		if err := mgr.GetFieldIndexer().IndexField(ctx, k.new(), k.name, k.extract); err != nil {
			return fmt.Errorf("index %q on %s: %w", k.name, k.typ.Name(), err)
		}
	}

	return nil
}

func (b *Binding) indexed(obj client.Object, name string) bool {
	typ := reflect.TypeOf(obj).Elem()
	for _, k := range b.indexes {
		if k.typ == typ && k.name == name {
			return true
		}
	}

	return false
}
