package schema

import (
	"fmt"
	"reflect"
	"regexp"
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
	r.prerelease = re

	return r
}

// Build requires a build part and replaces the identifiers allowed after the plus by the regular expression.
func (r SemverRule) Build(re string) SemverRule {
	r.build = re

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
	if r.prerelease != "" {
		out += fmt.Sprintf(".Prerelease(%q)", r.prerelease)
	}

	if r.build != "" {
		out += fmt.Sprintf(".Build(%q)", r.build)
	}

	return out
}

func (r SemverRule) check(t reflect.Type) error {
	if base(t).Kind() != reflect.String {
		return fmt.Errorf("%s needs a string, field is %s", r, t)
	}
	if r.noPrerelease && r.prerelease != "" {
		return fmt.Errorf("%s: NoPrerelease and Prerelease exclude each other", r)
	}
	if r.noBuild && r.build != "" {
		return fmt.Errorf("%s: NoBuild and Build exclude each other", r)
	}
	if err := r.checkPart(r.prerelease, "dash"); err != nil {
		return err
	}
	if err := r.checkPart(r.build, "plus"); err != nil {
		return err
	}
	if _, err := regexp.Compile(r.pattern()); err != nil {
		return fmt.Errorf("%s does not make a valid pattern: %w", r, err)
	}

	return nil
}

func (r SemverRule) checkPart(re, after string) error {
	if strings.HasPrefix(re, "^") || strings.HasSuffix(re, "$") {
		return fmt.Errorf("%s takes the part after the %s, without ^ or $", r, after)
	}
	if re != "" {
		if _, err := regexp.Compile(re); err != nil {
			return fmt.Errorf("%s is not a valid regular expression: %w", r, err)
		}
	}

	return nil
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
