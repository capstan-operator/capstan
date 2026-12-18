package operatortest

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/gkampitakis/go-snaps/snaps"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/apiutil"
	"sigs.k8s.io/yaml"
)

var rawSnaps = snaps.WithConfig(snaps.Raw())

// AssertSnapshot matches values against the test snapshot file.
// A single string is stored raw so multi-line terminal output stays readable.
func AssertSnapshot(t testing.TB, values ...any) {
	t.Helper()
	if len(values) == 1 {
		if text, ok := values[0].(string); ok {
			rawSnaps.MatchSnapshot(t, text)
			return
		}
	}
	snaps.MatchSnapshot(t, values...)
}

// AssertYAML renders objs as clean Kubernetes YAML and matches the result against the test snapshot file.
func AssertYAML(t testing.TB, objs ...client.Object) {
	t.Helper()
	rendered, err := renderObjectsYAML(objs...)
	if err != nil {
		t.Fatalf("render snapshot YAML: %v", err)
	}
	rawSnaps.MatchSnapshot(t, rendered)
}

// AssertSnapshot renders every object applied by the reconcile as YAML and matches the test snapshot file.
func (o *Outcome) AssertSnapshot() {
	o.t.Helper()
	AssertYAML(o.t, o.Result.Applied()...)
}

// AssertSnapshot matches the command stdout against the test snapshot file.
func (o *Output) AssertSnapshot() *Output {
	o.t.Helper()
	AssertSnapshot(o.t, o.Stdout)

	return o
}

func renderObjectsYAML(objs ...client.Object) (string, error) {
	docs := make([]string, 0, len(objs))
	for i, obj := range objs {
		doc, err := renderObjectYAML(obj)
		if err != nil {
			return "", fmt.Errorf("object %d (%T): %w", i, obj, err)
		}
		docs = append(docs, doc)
	}

	return strings.Join(docs, "\n\n"), nil
}

func renderObjectYAML(obj client.Object) (string, error) {
	cloned, ok := obj.DeepCopyObject().(client.Object)
	if !ok {
		return "", fmt.Errorf("deep copy %T does not implement client.Object", obj)
	}
	if cloned.GetObjectKind().GroupVersionKind().Empty() {
		if gvk, err := apiutil.GVKForObject(cloned, clientgoscheme.Scheme); err == nil {
			cloned.GetObjectKind().SetGroupVersionKind(gvk)
		}
	}

	raw, err := json.Marshal(cloned)
	if err != nil {
		return "", fmt.Errorf("marshal json: %w", err)
	}

	var data map[string]any
	if err := json.Unmarshal(raw, &data); err != nil {
		return "", fmt.Errorf("unmarshal json: %w", err)
	}
	stripEmptySnapshotFields(data)

	out, err := yaml.Marshal(data)
	if err != nil {
		return "", fmt.Errorf("marshal yaml: %w", err)
	}

	return strings.TrimRight(string(out), "\n"), nil
}

func stripEmptySnapshotFields(data map[string]any) {
	if meta, ok := data["metadata"].(map[string]any); ok {
		if meta["creationTimestamp"] == nil {
			delete(meta, "creationTimestamp")
		}
	}
	if status, exists := data["status"]; exists && isEmptyValue(status) {
		delete(data, "status")
	}
}

func isEmptyValue(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case bool:
		return !x
	case float64:
		return x == 0
	case string:
		return x == ""
	case []any:
		return len(x) == 0
	case map[string]any:
		for _, child := range x {
			if !isEmptyValue(child) {
				return false
			}
		}
		return true
	default:
		return false
	}
}
