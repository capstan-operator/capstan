package operator

import (
	"errors"
	"fmt"
	"os"
	"strings"

	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/apimachinery/pkg/runtime"

	"github.com/capstan-operator/capstan/crd"
	"github.com/capstan-operator/capstan/internal/diag"
)

type applyKind struct {
	explainKind
	Version     string
	Description string
	Schema      *apiextensionsv1.JSONSchemaProps
}

func (k applyKind) apiVersion() string {
	if k.Group == "" {
		return k.Version
	}

	return k.Group + "/" + k.Version
}

func (k applyKind) spec() *apiextensionsv1.JSONSchemaProps {
	spec := k.Schema.Properties["spec"]

	return &spec
}

func applyKindsOf(opts Options, withDocs bool) ([]applyKind, error) {
	var options []crd.Option
	if withDocs {
		wd, err := os.Getwd()
		if err != nil {
			return nil, err
		}
		types := opts.CustomTypes()
		objs := make([]runtime.Object, len(types))
		for i, t := range types {
			objs[i] = t.Object
		}
		options = append(options, crd.WithDocs(crd.ReadDocs(wd, objs...)))
	}
	defs, err := CustomResourceDefinitions(opts, crd.ConversionService{Name: "capstan", Namespace: "capstan"}, options...)
	if err != nil {
		return nil, err
	}
	kinds := make([]applyKind, 0, len(defs))
	for _, def := range defs {
		kind, err := applyKindOf(def)
		if err != nil {
			return nil, err
		}
		kinds = append(kinds, kind)
	}

	return kinds, nil
}

func applyKindOf(def *apiextensionsv1.CustomResourceDefinition) (applyKind, error) {
	for _, v := range def.Spec.Versions {
		if !v.Storage || v.Schema == nil || v.Schema.OpenAPIV3Schema == nil {
			continue
		}
		root := v.Schema.OpenAPIV3Schema

		return applyKind{
			Kind: def.Spec.Names.Kind, Group: def.Spec.Group, Plural: def.Spec.Names.Plural,
			Short: def.Spec.Names.ShortNames, Namespaced: def.Spec.Scope == apiextensionsv1.NamespaceScoped,
			Version:     v.Name,
			Description: firstSentence(root.Description),
			Schema:      root,
		}, nil
	}

	return applyKind{}, fmt.Errorf("the CRD %s has no storage version with a schema", def.Name)
}

func firstSentence(text string) string {
	text = strings.TrimSpace(text)
	line, _, _ := strings.Cut(text, "\n")
	if i := strings.Index(line, ". "); i >= 0 {
		line = line[:i+1]
	}

	return line
}

func applyExplainKinds(kinds []applyKind) []explainKind {
	out := make([]explainKind, len(kinds))
	for i, k := range kinds {
		out[i] = k.explainKind
	}

	return out
}

func resolveApplyKind(kinds []applyKind, word string) (applyKind, error) {
	resolved, err := resolveExplainKind(applyExplainKinds(kinds), word)
	if err != nil {
		if d, ok := errors.AsType[*diag.Diagnostic](err); ok && strings.HasPrefix(d.Message, "unknown kind") {
			return applyKind{}, unknownApplyKind(word, kinds)
		}

		return applyKind{}, err
	}
	for _, k := range kinds {
		if k.qualified() == resolved.qualified() {
			return k, nil
		}
	}

	return applyKind{}, fmt.Errorf("kind %q has no schema", word)
}
