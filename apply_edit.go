package operator

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"

	"sigs.k8s.io/yaml"
)

type yamlWriter struct{ b strings.Builder }

func editorYAML(kind applyKind, namespace, name string, spec map[string]any) string {
	var w yamlWriter
	w.b.WriteString("apiVersion: " + kind.apiVersion() + "\nkind: " + kind.Kind + "\nmetadata:\n  name: " + name + "\n")
	if kind.Namespaced && namespace != "" {
		w.b.WriteString("  namespace: " + namespace + "\n")
	}
	w.b.WriteString("spec:\n")
	w.object(kind.spec(), spec, 1)

	return w.b.String()
}

func (w *yamlWriter) line(depth int, text string) {
	for line := range strings.SplitSeq(text, "\n") {
		w.b.WriteString(strings.Repeat("  ", depth) + line + "\n")
	}
}

func (w *yamlWriter) object(n *node, values map[string]any, depth int) {
	for _, name := range propertyNames(n) {
		child := n.Properties[name]
		w.comment(&child, isRequired(n, name), depth)
		value, set := values[name]
		switch {
		case set:
			w.value(name, &child, value, depth)
		case kindOfNode(&child) == kindObject:
			w.line(depth, name+":")
			w.object(&child, nil, depth+1)
		case child.Default != nil:
			w.line(depth, "# "+name+": "+string(child.Default.Raw))
		default:
			w.line(depth, "# "+name+":")
		}
	}
}

func (w *yamlWriter) value(name string, n *node, value any, depth int) {
	if m, ok := value.(map[string]any); ok && kindOfNode(n) == kindObject {
		w.line(depth, name+":")
		w.object(n, m, depth+1)

		return
	}
	data, err := yaml.Marshal(value)
	if err != nil {
		w.line(depth, name+": "+fmt.Sprint(value))

		return
	}
	text := strings.TrimRight(string(data), "\n")
	switch value.(type) {
	case map[string]any, []any:
		w.line(depth, name+":\n"+indent(text, "  "))
	default:
		w.line(depth, name+": "+text)
	}
}

func indent(text, prefix string) string {
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		lines[i] = prefix + l
	}

	return strings.Join(lines, "\n")
}

func (w *yamlWriter) comment(n *node, required bool, depth int) {
	if text := strings.TrimSpace(n.Description); text != "" {
		w.line(depth, "# "+strings.ReplaceAll(text, "\n", "\n# "))
	}
	var facts []string
	if required {
		facts = append(facts, "required")
	}
	if n.Default != nil {
		facts = append(facts, "default "+string(n.Default.Raw))
	}
	if len(n.Enum) > 0 {
		values := make([]string, len(n.Enum))
		for i, e := range n.Enum {
			values[i] = string(e.Raw)
		}
		facts = append(facts, "one of "+strings.Join(values, ", "))
	}
	if limits := strings.Trim(strings.TrimSpace(limitsOf(n)), "()"); limits != "" {
		facts = append(facts, limits)
	}
	if len(facts) > 0 {
		w.line(depth, "# "+strings.Join(facts, " · "))
	}
}

func editorCommand() (string, []string) {
	for _, name := range []string{"VISUAL", "EDITOR"} {
		if fields := strings.Fields(os.Getenv(name)); len(fields) > 0 {
			return fields[0], fields[1:]
		}
	}
	if runtime.GOOS == "windows" {
		return "notepad", nil
	}

	return "vi", nil
}

func editInEditor(ctx context.Context, text string) (string, error) {
	file, err := os.CreateTemp("", "capstan-apply-*.yaml")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.Remove(file.Name()) }()
	if _, err := file.WriteString(text); err != nil {
		return "", err
	}
	if err := file.Close(); err != nil {
		return "", err
	}
	name, args := editorCommand()
	cmd := exec.CommandContext(ctx, name, slices.Concat(args, []string{file.Name()})...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stderr, os.Stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("the editor %s failed: %w", name, err)
	}
	edited, err := os.ReadFile(file.Name())

	return string(edited), err
}

func specOfYAML(text string) (map[string]any, error) {
	var doc map[string]any
	if err := yaml.Unmarshal([]byte(text), &doc); err != nil {
		return nil, err
	}
	spec, _ := doc["spec"].(map[string]any)
	if spec == nil {
		spec = map[string]any{}
	}
	dropNulls(spec)

	return spec, nil
}

func dropNulls(m map[string]any) {
	for key, value := range m {
		switch v := value.(type) {
		case nil:
			delete(m, key)
		case map[string]any:
			dropNulls(v)
			if len(v) == 0 {
				delete(m, key)
			}
		}
	}
}
