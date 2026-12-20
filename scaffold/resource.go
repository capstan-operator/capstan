package scaffold

import (
	"cmp"
	"fmt"
	"go/token"
	"regexp"
	"strings"
	"unicode"
)

const defaultVersion = "v1"

var (
	groupName   = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)+$`)
	versionName = regexp.MustCompile(`^v[1-9][0-9]*((alpha|beta)[1-9][0-9]*)?$`)
	shortName   = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`)
	kindName    = regexp.MustCompile(`^[A-Z][A-Za-z0-9]*$`)
)

// Resource holds the names a new resource is generated from.
type Resource struct {
	Kind    string
	Group   string
	Version string
	Short   string
	Module  string
	Field   string
}

const defaultField = "message"

var fieldName = regexp.MustCompile(`^[a-z][A-Za-z0-9]*$`)

var specMembers = map[string]bool{"Rules": true}

// WithField names the spec field that the reconcile copies into the status. The default is message.
func (r Resource) WithField(name string) (Resource, error) {
	if name == "" {
		return r, nil
	}
	if !fieldName.MatchString(name) {
		return Resource{}, refuse(fmt.Sprintf("field %q must start with a lowercase letter and hold only letters and digits, such as greet", name), "pass a field such as --field=greet")
	}
	if token.IsKeyword(name) {
		return Resource{}, refuse(fmt.Sprintf("field %q is a Go keyword", name), "pass another name with --field")
	}
	if specMembers[exported(name)] {
		return Resource{}, refuse(fmt.Sprintf("field %q clashes with the %s method of the generated spec", name, exported(name)), "pass another name with --field")
	}
	r.Field = name

	return r, nil
}

func exported(name string) string { return strings.ToUpper(name[:1]) + name[1:] }

// FieldJSON is the JSON name of the spec field.
func (r Resource) FieldJSON() string { return cmp.Or(r.Field, defaultField) }

// FieldName is the Go name of the spec field.
func (r Resource) FieldName() string { return exported(r.FieldJSON()) }

// NewResource validates the names and derives the rest using version v1. The caller sets Module.
func NewResource(kind, group, short string) (Resource, error) {
	return NewResourceWithVersion(kind, group, defaultVersion, short)
}

// NewResourceWithVersion validates the names and version and derives the rest. The caller sets Module.
func NewResourceWithVersion(kind, group, apiVersion, short string) (Resource, error) {
	var problems []problem
	if !kindName.MatchString(kind) || !token.IsIdentifier(kind) {
		problems = append(problems, kindProblem(kind))
	}
	if !groupName.MatchString(group) {
		problems = append(problems, problem{
			message: fmt.Sprintf("group %q must be a lowercase domain with at least one dot, such as db.acme.io", group),
			help:    "pass a group such as --group=db.acme.io",
		})
	}
	if !versionName.MatchString(apiVersion) {
		problems = append(problems, problem{
			message: fmt.Sprintf("version %q must be a Kubernetes API version, such as v1, v1alpha1 or v1beta1", apiVersion),
			help:    "pass a version such as --version=v1",
		})
	}
	if short != "" && !shortName.MatchString(short) {
		problems = append(problems, problem{
			message: fmt.Sprintf("short name %q must be lowercase letters, digits and dashes", short),
			help:    "pass a short name such as --short=wd",
		})
	}
	if len(problems) > 0 {
		return Resource{}, invalid(problems...)
	}

	lower := strings.ToLower(kind)
	if token.IsKeyword(lower) {
		return Resource{}, refuse(fmt.Sprintf("kind %q gives the Go keyword %q as package name", kind, lower), "pick another name for the kind")
	}
	if importedPackages[lower] || lower == apiVersion {
		return Resource{}, refuse(fmt.Sprintf("kind %q gives the package name %q, which the generated files already import", kind, lower), "pick another name for the kind")
	}
	if short == lower {
		return Resource{}, refuse(fmt.Sprintf("short name %q equals the lowercase kind, so it adds nothing", short), "pass another --short, or leave it out")
	}

	return Resource{Kind: kind, Group: group, Version: apiVersion, Short: short}, nil
}

// Lower is the lowercase kind, used as package and file name.
func (r Resource) Lower() string { return strings.ToLower(r.Kind) }

var takenNames = map[string]bool{
	"operator": true, "operatortest": true, "factory": true, "tests": true, "testing": true,
	"outcome": true, "ready": true, "cluster": true, "modify": true, "new": true,
}

var importedPackages = map[string]bool{"operator": true, "operatortest": true, "factory": true, "testing": true, "c": true, "cfg": true}

// Var is the kind as a variable name, or "subject" when the name is already used in the generated files.
func (r Resource) Var() string {
	return r.variable("", strings.ToLower(r.Kind[:1])+r.Kind[1:], "subject", "item")
}

// TestVar is a variable name for the reconcile test, which also imports the package named after the lowercase kind.
func (r Resource) TestVar() string { return r.variable(r.Lower(), "subject", "item") }

func (r Resource) variable(avoid string, candidates ...string) string {
	for _, candidate := range candidates {
		if !takenNames[candidate] && candidate != avoid && candidate != r.Version && !token.IsKeyword(candidate) && len(candidate) > 1 {
			return candidate
		}
	}

	return "obj"
}

// Words is the kind as lowercase words, for doc comments.
func (r Resource) Words() string {
	var words []string
	start := 0
	runes := []rune(r.Kind)
	for i := 1; i < len(runes); i++ {
		if unicode.IsUpper(runes[i]) && (unicode.IsLower(runes[i-1]) || i+1 < len(runes) && unicode.IsLower(runes[i+1])) {
			words = append(words, string(runes[start:i]))
			start = i
		}
	}
	words = append(words, string(runes[start:]))

	return strings.ToLower(strings.Join(words, " "))
}

// Article is "a" or "an" for the kind.
func (r Resource) Article() string {
	if strings.ContainsRune("AEIOU", rune(r.Kind[0])) {
		return "an"
	}

	return "a"
}
