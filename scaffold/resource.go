package scaffold

import (
	"errors"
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
}

// NewResource validates the names and derives the rest using version v1. The caller sets Module.
func NewResource(kind, group, short string) (Resource, error) {
	return NewResourceWithVersion(kind, group, defaultVersion, short)
}

// NewResourceWithVersion validates the names and version and derives the rest. The caller sets Module.
func NewResourceWithVersion(kind, group, apiVersion, short string) (Resource, error) {
	var errs []error
	if !kindName.MatchString(kind) || !token.IsIdentifier(kind) {
		errs = append(errs, fmt.Errorf("kind %q must be an exported Go identifier made of letters and digits", kind))
	}
	if !groupName.MatchString(group) {
		errs = append(errs, fmt.Errorf("group %q must be a lowercase domain with at least one dot, such as db.acme.io", group))
	}
	if !versionName.MatchString(apiVersion) {
		errs = append(errs, fmt.Errorf(
			"version %q must be a Kubernetes API version, such as v1, v1alpha1 or v1beta1",
			apiVersion,
		))
	}
	if short != "" && !shortName.MatchString(short) {
		errs = append(errs, fmt.Errorf("short name %q must be lowercase letters, digits and dashes", short))
	}
	if err := errors.Join(errs...); err != nil {
		return Resource{}, err
	}

	lower := strings.ToLower(kind)
	if token.IsKeyword(lower) {
		return Resource{}, fmt.Errorf("kind %q gives the Go keyword %q as package name", kind, lower)
	}
	if short == lower {
		return Resource{}, fmt.Errorf("short name %q equals the lowercase kind, so it adds nothing", short)
	}

	return Resource{Kind: kind, Group: group, Version: apiVersion, Short: short}, nil
}

// Lower is the lowercase kind, used as package and file name.
func (r Resource) Lower() string { return strings.ToLower(r.Kind) }

var takenNames = map[string]bool{
	"operator": true, "operatortest": true, "appsv1": true, "corev1": true, "metav1": true,
	"factory": true, "tests": true, "testing": true, "outcome": true, "sts": true,
	"labels": true, "cluster": true, "modify": true, "new": true,
}

// Var is the kind as a variable name, or "subject" when the name is already used in the stubs.
func (r Resource) Var() string {
	name := strings.ToLower(r.Kind[:1]) + r.Kind[1:]
	if takenNames[name] || name == r.Version || token.IsKeyword(name) || len(name) == 1 {
		return "subject"
	}

	return name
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
