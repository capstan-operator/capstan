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

func savedDirName(kind applyKind) string {
	if kind.Group == "" {
		return strings.ToLower(kind.Kind)
	}

	return strings.ToLower(kind.Kind) + "." + kind.Group
}

func savedPath(root string, kind applyKind, name string) string {
	return filepath.Join(root, savedDirName(kind), name+".yaml")
}

func legacySavedPath(root, kind, name string) string {
	return filepath.Join(root, strings.ToLower(kind), name+".yaml")
}

func legacyBelongsTo(path string, kind applyKind) bool {
	obj, err := readObjectFile(path)
	if err != nil {
		return false
	}
	apiVersion, _ := obj["apiVersion"].(string)
	group, _, _ := strings.Cut(apiVersion, "/")

	return group == kind.Group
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
	obj, err := readObjectFile(savedPath(dir, kind, name))
	if errors.Is(err, fs.ErrNotExist) {
		legacy := legacySavedPath(dir, kind.Kind, name)
		if !legacyBelongsTo(legacy, kind) {
			return nil, false, nil
		}
		obj, err = readObjectFile(legacy)
	}

	return obj, err == nil, err
}

func listSaved(dir string, kinds []applyKind) []savedObject {
	var found []savedObject
	for _, kind := range kinds {
		seen := map[string]bool{}
		for _, folder := range []string{savedDirName(kind), strings.ToLower(kind.Kind)} {
			entries, err := os.ReadDir(filepath.Join(dir, folder))
			if err != nil {
				continue
			}
			for _, e := range entries {
				name, ok := strings.CutSuffix(e.Name(), ".yaml")
				path := filepath.Join(dir, folder, e.Name())
				if !ok || e.IsDir() || seen[name] || folder != savedDirName(kind) && !legacyBelongsTo(path, kind) {
					continue
				}
				seen[name] = true
				found = append(found, savedObject{kind: kind.Kind, name: name, path: path})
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
