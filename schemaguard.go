package operator

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"sigs.k8s.io/crdify/pkg/config"
	"sigs.k8s.io/crdify/pkg/runner"

	"github.com/capstan-operator/capstan/crd"
)

func schemaPath(version string) string { return filepath.Join("api", version, "schema.json") }

func versionsOf(defs []*apiextensionsv1.CustomResourceDefinition) []string {
	var out []string
	for _, def := range defs {
		for _, v := range def.Spec.Versions {
			if !slices.Contains(out, v.Name) {
				out = append(out, v.Name)
			}
		}
	}
	slices.Sort(out)

	return out
}

func onlyVersion(def *apiextensionsv1.CustomResourceDefinition, version string) *apiextensionsv1.CustomResourceDefinition {
	out := def.DeepCopy()
	out.Spec.Versions = slices.DeleteFunc(out.Spec.Versions, func(v apiextensionsv1.CustomResourceDefinitionVersion) bool { return v.Name != version })
	if len(out.Spec.Versions) == 0 {
		return nil
	}

	return out
}

func definitionsOf(defs []*apiextensionsv1.CustomResourceDefinition, version string) []*apiextensionsv1.CustomResourceDefinition {
	var out []*apiextensionsv1.CustomResourceDefinition
	for _, def := range defs {
		if only := onlyVersion(def, version); only != nil {
			out = append(out, only)
		}
	}

	return out
}

// schemaFiles renders api/<version>/schema.json for every version of defs, keyed by path.
func schemaFiles(defs []*apiextensionsv1.CustomResourceDefinition) (map[string][]byte, error) {
	files := map[string][]byte{}
	for _, version := range versionsOf(defs) {
		data, err := crd.MarshalJSON(definitionsOf(defs, version))
		if err != nil {
			return nil, err
		}
		files[schemaPath(version)] = data
	}

	return files, nil
}

func releasedVersions(root string, defs []*apiextensionsv1.CustomResourceDefinition) ([]string, error) {
	files, err := filepath.Glob(filepath.Join(root, schemaPath("*")))
	if err != nil {
		return nil, err
	}
	versions := versionsOf(defs)
	for _, file := range files {
		if name := filepath.Base(filepath.Dir(file)); !slices.Contains(versions, name) {
			versions = append(versions, name)
		}
	}
	slices.Sort(versions)

	return versions, nil
}

// breakingChanges compares defs with the schema.json files under root and describes every breaking change.
// A version with no schema.json has nothing to break, and a released version missing from defs is gone.
func breakingChanges(root string, defs []*apiextensionsv1.CustomResourceDefinition) ([]breakage, error) {
	cfg, err := config.Load("")
	if err != nil {
		return nil, err
	}
	cfg.UnhandledEnforcement = config.EnforcementPolicyError
	cfg.Validations = append(cfg.Validations, config.ValidationConfig{Name: "description", Enforcement: config.EnforcementPolicyNone})
	checker, err := runner.New(cfg, guardRegistry())
	if err != nil {
		return nil, err
	}

	var problems []breakage
	versions, err := releasedVersions(root, defs)
	if err != nil {
		return nil, err
	}
	for _, version := range versions {
		data, err := os.ReadFile(filepath.Join(root, schemaPath(version)))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		released, err := crd.UnmarshalJSON(data)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", schemaPath(version), err)
		}
		for _, old := range released {
			crd.RefreshParentDefaults(old)
			crd.MoveOptionalImmutables(old)
			current := findDefinition(definitionsOf(defs, version), old.Name)
			if current == nil {
				problems = append(problems, breakage{version: version, crd: old.Name, kind: old.Spec.Names.Kind, text: fmt.Sprintf("%s %s: the kind is gone", version, old.Name)})
				continue
			}
			crd.DropAddedParentDefaults(old, current)
			if results := checker.Run(old, current); results.HasFailures() {
				problems = append(problems, breakage{
					version:    version,
					crd:        old.Name,
					kind:       old.Spec.Names.Kind,
					properties: failedProperties(results),
					text:       fmt.Sprintf("%s %s:\n%s", version, old.Name, strings.TrimSpace(results.RenderPlainText())),
				})
			}
		}
	}

	return problems, nil
}

func findDefinition(defs []*apiextensionsv1.CustomResourceDefinition, name string) *apiextensionsv1.CustomResourceDefinition {
	for _, def := range defs {
		if def.Name == name {
			return def
		}
	}

	return nil
}
