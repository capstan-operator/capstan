package operator

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"sigs.k8s.io/crdify/pkg/runner"
	"sigs.k8s.io/crdify/pkg/validators/version"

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
	for _, versioned := range append(append([]version.VersionedPropertyComparisonResult{}, results.SameVersionValidation...), results.ServedVersionValidation...) {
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

func propertyOffset(data []byte, crdName, property string) (int, bool) {
	want := propertySegments(property)
	if len(want) == 0 {
		return 0, false
	}
	defs, err := crd.UnmarshalJSON(data)
	if err != nil {
		return 0, false
	}
	index := -1
	for i, def := range defs {
		if def.Name == crdName {
			index = i
		}
	}
	if index < 0 {
		return 0, false
	}

	return walkForKey(data, index, want)
}

type level struct {
	array bool
	index int
	key   string
	await bool
}

func walkForKey(data []byte, crdIndex int, want []string) (int, bool) {
	dec := json.NewDecoder(bytes.NewReader(data))
	var stack []*level
	for {
		tok, err := dec.Token()
		if err != nil {
			return 0, false
		}
		if top := lastLevel(stack); top != nil && !top.array && top.await {
			key, isKey := tok.(string)
			if isKey {
				top.key, top.await = key, false
				if matches(stack, crdIndex, want) {
					return keyStart(data, int(dec.InputOffset()), key), true
				}

				continue
			}
		}
		switch tok {
		case json.Delim('{'):
			enterElement(stack)
			stack = append(stack, &level{await: true})
		case json.Delim('['):
			enterElement(stack)
			stack = append(stack, &level{array: true, index: -1})
		case json.Delim('}'), json.Delim(']'):
			stack = stack[:len(stack)-1]
			markValueDone(stack)
		default:
			markValueDone(stack)
		}
	}
}

func enterElement(stack []*level) {
	if top := lastLevel(stack); top != nil && top.array {
		top.index++
	}
}

func lastLevel(stack []*level) *level {
	if len(stack) == 0 {
		return nil
	}

	return stack[len(stack)-1]
}

func markValueDone(stack []*level) {
	if top := lastLevel(stack); top != nil && !top.array {
		top.await = true
	}
}

func keyStart(data []byte, end int, key string) int {
	return end - len(fmt.Sprintf("%q", key))
}

func matches(stack []*level, crdIndex int, want []string) bool {
	if len(stack) < 2 || !stack[0].array || stack[0].index != crdIndex {
		return false
	}
	var keys []string
	for _, l := range stack[1:] {
		if l.array {
			keys = append(keys, "[]")

			continue
		}
		keys = append(keys, l.key)
	}
	cut := -1
	for i, k := range keys {
		if k == "openAPIV3Schema" {
			cut = i
		}
	}
	if cut < 0 {
		return false
	}
	logical := logicalPath(keys[cut+1:])

	return strings.Join(logical, ".") == strings.Join(want, ".")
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
