package operator

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"sigs.k8s.io/yaml"
)

var savedRoot = filepath.Join("bin", "apis")

type savedObject struct {
	kind string
	name string
	path string
}

func savedPath(root, kind, name string) string {
	return filepath.Join(root, strings.ToLower(kind), name+".yaml")
}

func readObjectFile(path string) (map[string]any, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var obj map[string]any
	if err := yaml.Unmarshal(data, &obj); err != nil {
		return nil, err
	}

	return obj, nil
}

func writeObjectFile(path string, obj map[string]any) error {
	data, err := yaml.Marshal(obj)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}

	return os.WriteFile(path, data, 0o644)
}

func loadSaved(dir string, kind applyKind, name string) (map[string]any, bool, error) {
	obj, err := readObjectFile(savedPath(dir, kind.Kind, name))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}

	return obj, err == nil, err
}

func listSaved(dir string, kinds []applyKind) []savedObject {
	var found []savedObject
	for _, kind := range kinds {
		entries, err := os.ReadDir(filepath.Join(dir, strings.ToLower(kind.Kind)))
		if err != nil {
			continue
		}
		for _, e := range entries {
			if name, ok := strings.CutSuffix(e.Name(), ".yaml"); ok && !e.IsDir() {
				found = append(found, savedObject{kind: kind.Kind, name: name, path: filepath.Join(dir, strings.ToLower(kind.Kind), e.Name())})
			}
		}
	}
	slices.SortFunc(found, func(a, b savedObject) int { return strings.Compare(a.kind+"/"+a.name, b.kind+"/"+b.name) })

	return found
}

func savedNames(dir string, kind applyKind) []string {
	var names []string
	for _, s := range listSaved(dir, []applyKind{kind}) {
		names = append(names, s.name)
	}

	return names
}
