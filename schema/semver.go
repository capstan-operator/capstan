package schema

import (
	"fmt"
	"reflect"
	"regexp"
	"regexp/syntax"
	"slices"
	"strings"
)

const (
	semverNumber     = `(?:0|[1-9][0-9]*)`
	semverIdentifier = `(?:0|[1-9][0-9]*|[0-9]*[A-Za-z-][0-9A-Za-z-]*)`
	semverPrerelease = semverIdentifier + `(?:\.` + semverIdentifier + `)*`
	semverBuild      = `[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*`
)

// SemverRule requires a string to be a semantic version. Build it with Semver and narrow it with its methods.
type SemverRule struct {
	requireV     bool
	noPrerelease bool
	noBuild      bool
	prerelease   string
	build        string
	prereleaseOn bool
	buildOn      bool
}

// Semver requires a string to be a semantic version 2.0.0, with an optional leading v.
func Semver() SemverRule { return SemverRule{} }

// RequireVPrefix makes the leading v mandatory.
func (r SemverRule) RequireVPrefix() SemverRule {
	r.requireV = true

	return r
}

// NoPrerelease refuses a pre-release part such as -rc.1.
func (r SemverRule) NoPrerelease() SemverRule {
	r.noPrerelease = true

	return r
}

// NoBuild refuses build metadata such as +b5.
func (r SemverRule) NoBuild() SemverRule {
	r.noBuild = true

	return r
}

// Prerelease requires a pre-release part and replaces the identifiers allowed after the dash by the regular expression.
func (r SemverRule) Prerelease(re string) SemverRule {
	r.prerelease, r.prereleaseOn = re, true

	return r
}

// Build requires a build part and replaces the identifiers allowed after the plus by the regular expression.
func (r SemverRule) Build(re string) SemverRule {
	r.build, r.buildOn = re, true

	return r
}

func (SemverRule) rule() {}

func (r SemverRule) String() string {
	out := "Semver()"
	if r.requireV {
		out += ".RequireVPrefix()"
	}
	if r.noPrerelease {
		out += ".NoPrerelease()"
	}
	if r.noBuild {
		out += ".NoBuild()"
	}
	if r.prereleaseOn {
		out += fmt.Sprintf(".Prerelease(%q)", r.prerelease)
	}

	if r.buildOn {
		out += fmt.Sprintf(".Build(%q)", r.build)
	}

	return out
}

func (r SemverRule) check(t reflect.Type) error {
	if base(t).Kind() != reflect.String {
		return fmt.Errorf("%s needs a string, field is %s", r, t)
	}
	if r.noPrerelease && r.prereleaseOn {
		return fmt.Errorf("%s: NoPrerelease and Prerelease exclude each other", r)
	}
	if r.noBuild && r.buildOn {
		return fmt.Errorf("%s: NoBuild and Build exclude each other", r)
	}
	if err := r.checkPart("Prerelease", r.prerelease, r.prereleaseOn, "dash"); err != nil {
		return err
	}
	if err := r.checkPart("Build", r.build, r.buildOn, "plus"); err != nil {
		return err
	}
	if _, err := regexp.Compile(r.pattern()); err != nil {
		return fmt.Errorf("%s does not make a valid pattern: %w", r, err)
	}

	return nil
}

func (r SemverRule) checkPart(method, re string, set bool, after string) error {
	if !set {
		return nil
	}
	if re == "" {
		return fmt.Errorf("%s: %s needs a pattern", r, method)
	}
	tree, err := syntax.Parse(re, syntax.Perl)
	if err != nil {
		return fmt.Errorf("%s is not a valid regular expression: %w", r, err)
	}
	if hasAnchor(tree) {
		return fmt.Errorf("%s takes the part after the %s, without ^ or $", r, after)
	}

	return nil
}

func hasAnchor(re *syntax.Regexp) bool {
	switch re.Op {
	case syntax.OpBeginText, syntax.OpEndText, syntax.OpBeginLine, syntax.OpEndLine:
		return true
	}

	return slices.ContainsFunc(re.Sub, hasAnchor)
}

func (r SemverRule) pattern() string {
	var b strings.Builder
	b.WriteString("^")
	if r.requireV {
		b.WriteString("v")
	} else {
		b.WriteString("v?")
	}
	b.WriteString(semverNumber + `\.` + semverNumber + `\.` + semverNumber)
	switch {
	case r.noPrerelease:
	case r.prerelease != "":
		b.WriteString("-(?:" + r.prerelease + ")")
	default:
		b.WriteString("(?:-" + semverPrerelease + ")?")
	}
	switch {
	case r.noBuild:
	case r.build != "":
		b.WriteString(`\+(?:` + r.build + ")")
	default:
		b.WriteString(`(?:\+` + semverBuild + `)?`)
	}
	b.WriteString("$")

	return b.String()
}

func declaresPattern(rule Rule) bool {
	switch rule.(type) {
	case patternRule, SemverRule:
		return true
	}

	return false
}
