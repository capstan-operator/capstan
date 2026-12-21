package operator

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"sigs.k8s.io/crdify/pkg/runner"

	"github.com/capstan-operator/capstan/crd"
	"github.com/capstan-operator/capstan/internal/diag"
)

type finding struct{ property, message string }

type breakage struct {
	version    string
	crd        string
	kind       string
	properties []finding
	text       string
}

func failedProperties(results *runner.Results) []finding {
	var found []finding
	for _, validation := range results.CRDValidation {
		for _, message := range validation.Errors {
			if at := strings.Index(message, "^"); at >= 0 {
				found = append(found, finding{property: message[at:], message: strings.TrimSpace(strings.SplitN(message[:at], " : ", 2)[0])})
			}
		}
	}
	for _, versioned := range slices.Concat(results.SameVersionValidation, results.ServedVersionValidation) {
		for _, property := range versioned.PropertyComparisons {
			for _, comparison := range property.ComparisonResults {
				for _, message := range comparison.Errors {
					found = append(found, finding{property: property.Property, message: message})
				}
			}
		}
	}

	return found
}

func breakingChangesError(root string, problems []breakage) error {
	texts := make([]string, len(problems))
	for i, p := range problems {
		texts[i] = p.text
	}
	first := problems[0]
	d := &diag.Diagnostic{
		Message: "the code breaks the released schema of " + first.crd + " " + first.version + ", nothing was written",
		Cause:   errors.New(strings.Join(texts, "\n")),
		Notes:   []string{"objects stored with a released version must stay valid, so its schema may not lose or change a field"},
		Helps: []string{
			"run `capstan make:version " + nextVersion(first.version) + " " + first.kind + "` to change the kind in a new version",
			"or put the field back in the Go type so it matches the released schema",
		},
	}
	locate(root, first, d)

	return d
}

func locate(root string, p breakage, d *diag.Diagnostic) {
	path := schemaPath(p.version)
	d.Location = path
	if len(p.properties) == 0 {
		return
	}
	data, err := os.ReadFile(filepath.Join(root, path))
	if err != nil {
		return
	}
	for _, f := range p.properties {
		offset, ok := propertyOffset(data, p.crd, f.property)
		if !ok {
			continue
		}
		line, column := lineAndColumn(data, offset)
		text := strings.TrimRight(strings.SplitN(string(data[offset-column+1:]), "\n", 2)[0], "\r")
		d.Location = path + ":" + strconv.Itoa(line)
		d.Snippet = &diag.Snippet{Line: line, Text: text, Column: column, Width: len(strconv.Quote(lastSegment(f.property))), Label: f.message}

		return
	}
}

func lastSegment(property string) string {
	segments := propertySegments(property)

	return segments[len(segments)-1]
}

var versionNumber = regexp.MustCompile(`^v(\d+)`)

func nextVersion(version string) string {
	m := versionNumber.FindStringSubmatch(version)
	if m == nil {
		return "<next>"
	}
	n, _ := strconv.Atoi(m[1])

	return "v" + strconv.Itoa(n+1)
}

func lineAndColumn(data []byte, offset int) (int, int) {
	before := data[:offset]
	line := bytes.Count(before, []byte("\n")) + 1

	return line, offset - (bytes.LastIndexByte(before, '\n') + 1) + 1
}

func propertySegments(property string) []string {
	property = strings.TrimPrefix(strings.TrimPrefix(property, "^"), ".")
	if property == "" {
		return nil
	}

	return strings.Split(property, ".")
}

var keyLine = regexp.MustCompile(`^( *)("(?:[^"\\]|\\.)*"): `)

func propertyOffset(data []byte, crdName, property string) (int, bool) {
	want := strings.Join(propertySegments(property), ".")
	defs, err := crd.UnmarshalJSON(data)
	if err != nil || want == "" {
		return 0, false
	}
	index := slices.IndexFunc(defs, func(def *apiextensionsv1.CustomResourceDefinition) bool { return def.Name == crdName })
	if index < 0 {
		return 0, false
	}

	var path []string
	element := -1
	offset := 0
	for _, line := range strings.SplitAfter(string(data), "\n") {
		lineStart := offset
		offset += len(line)
		indent := len(line) - len(strings.TrimLeft(line, " "))
		path = append(path[:min(indent/2, len(path))], "")
		if indent == 2 && strings.HasPrefix(line[indent:], "{") {
			element++
		}
		m := keyLine.FindStringSubmatch(line)
		if m == nil || element != index {
			continue
		}
		var key string
		if json.Unmarshal([]byte(m[2]), &key) != nil {
			continue
		}
		path[len(path)-1] = key
		if root := lastIndex(path, "openAPIV3Schema"); root >= 0 && strings.Join(logicalPath(path[root+1:]), ".") == want {
			return lineStart + indent, true
		}
	}

	return 0, false
}

func logicalPath(keys []string) []string {
	var out []string
	for i := 0; i < len(keys); i++ {
		switch keys[i] {
		case "properties":
			if i+1 < len(keys) {
				out = append(out, keys[i+1])
				i++
			}
		case "items":
			out = append(out, "items")
		}
	}

	return out
}

func lastIndex(path []string, key string) int {
	for i, p := range slices.Backward(path) {
		if p == key {
			return i
		}
	}

	return -1
}
