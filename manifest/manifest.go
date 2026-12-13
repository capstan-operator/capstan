// Package manifest renders the CRDs, RBAC, webhook configurations and settings objects of an operator as YAML files.
package manifest

import (
	"bytes"
	"fmt"
	"path"
	"regexp"
	"slices"

	admissionregistrationv1 "k8s.io/api/admissionregistration/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/yaml"

	"github.com/capstan-operator/capstan/crd"
)

var nameFormat = regexp.MustCompile(`^[a-z]([a-z0-9-]*[a-z0-9])?$`)

// Dirs are the folders of the output directory that Files fills.
var Dirs = []string{"crds", "rbac", "settings", "webhooks"}

// Spec is everything the files are built from.
type Spec struct {
	Name        string
	CRDs        []*apiextensionsv1.CustomResourceDefinition
	Roles       []runtime.Object
	MemberRoles []runtime.Object
	Settings    []*unstructured.Unstructured
	Validating  *admissionregistrationv1.ValidatingWebhookConfiguration
	Mutating    *admissionregistrationv1.MutatingWebhookConfiguration
}

func (s Spec) validate() error {
	if !nameFormat.MatchString(s.Name) {
		return fmt.Errorf("Options.Name %q must be lowercase letters, digits and dashes, starting with a letter: the manifests are named after it", s.Name)
	}

	return nil
}

// Files renders the files keyed by their path inside the output directory.
func (s Spec) Files() (map[string][]byte, error) {
	if err := s.validate(); err != nil {
		return nil, err
	}
	files := map[string][]byte{}
	for _, def := range s.CRDs {
		doc, err := crd.YAML(def)
		if err != nil {
			return nil, err
		}
		files[path.Join("crds", def.Name+".yaml")] = doc
	}

	if len(s.Roles) > 0 {
		docs := make([][]byte, len(s.Roles))
		for i, role := range s.Roles {
			doc, err := document(role)
			if err != nil {
				return nil, err
			}
			docs[i] = doc
		}
		files["rbac/role.yaml"] = join(docs...)
	}

	if len(s.MemberRoles) > 0 {
		docs := make([][]byte, len(s.MemberRoles))
		for i, role := range s.MemberRoles {
			doc, err := document(role)
			if err != nil {
				return nil, err
			}
			docs[i] = doc
		}
		files["rbac/member-role.yaml"] = join(docs...)
	}

	if s.Validating != nil {
		doc, err := document(s.Validating)
		if err != nil {
			return nil, err
		}
		files["webhooks/validating.yaml"] = doc
	}
	if s.Mutating != nil {
		doc, err := document(s.Mutating)
		if err != nil {
			return nil, err
		}
		files["webhooks/mutating.yaml"] = doc
	}

	byName := map[string][][]byte{}
	for _, obj := range s.Settings {
		doc, err := yaml.Marshal(obj.Object)
		if err != nil {
			return nil, err
		}
		byName[obj.GetName()] = append(byName[obj.GetName()], doc)
	}
	for name, docs := range byName {
		files[path.Join("settings", name+".yaml")] = join(docs...)
	}

	return files, nil
}

// Install renders the CRDs as one multi-document YAML.
func (s Spec) Install() ([]byte, error) {
	if err := s.validate(); err != nil {
		return nil, err
	}
	docs := make([][]byte, 0, len(s.CRDs))
	for _, def := range s.CRDs {
		doc, err := crd.YAML(def)
		if err != nil {
			return nil, err
		}
		docs = append(docs, doc)
	}

	return join(docs...), nil
}

func document(obj runtime.Object) ([]byte, error) {
	fields, err := runtime.DefaultUnstructuredConverter.ToUnstructured(obj)
	if err != nil {
		return nil, err
	}
	delete(fields, "status")

	return yaml.Marshal(fields)
}

func join(docs ...[]byte) []byte {
	var out bytes.Buffer
	for i, d := range docs {
		if i > 0 {
			out.WriteString("---\n")
		}
		out.Write(bytes.TrimRight(d, "\n"))
		out.WriteString("\n")
	}

	return out.Bytes()
}

// Differences lists what is missing from, stale in or different between the wanted files and the files on disk, sorted.
func Differences(want, have map[string][]byte) []string {
	var out []string
	for name, content := range want {
		got, ok := have[name]
		switch {
		case !ok:
			out = append(out, name+": missing")
		case !bytes.Equal(got, content):
			out = append(out, name+": differs")
		}
	}
	for name := range have {
		if _, ok := want[name]; !ok {
			out = append(out, name+": not generated")
		}
	}
	slices.Sort(out)

	return out
}
