package schema_test

import (
	"regexp"
	"strings"
	"testing"

	"github.com/capstan-operator/capstan/schema"
)

type versionCase struct {
	version string
	valid   bool
}

var semverVariants = map[string]struct {
	rule  func() schema.Rule
	cases []versionCase
}{
	"default": {
		rule: func() schema.Rule { return schema.Semver() },
		cases: []versionCase{
			{"1.30.2", true}, {"v1.30.2", true}, {"0.0.0", true}, {"10.20.30", true},
			{"v1.30.2-k3s1", true}, {"1.0.0-alpha", true}, {"1.0.0-alpha.1", true}, {"1.0.0-0.3.7", true},
			{"1.0.0-x-y-z.--", true}, {"v2.0.0-rc.1+b5", true}, {"1.0.0+20130313144700", true}, {"1.0.0-beta+exp.sha.5114f85", true},
			{"1.0.0+0.build-1", true},
			{"", false}, {"1.2", false}, {"v1.2", false}, {"1.2.3.4", false}, {"01.2.3", false}, {"1.02.3", false}, {"1.2.03", false},
			{"vv1.2.3", false}, {"V1.2.3", false}, {"1.2.3-", false}, {"1.2.3-.a", false}, {"1.2.3-a..b", false}, {"1.2.3-01", false},
			{"1.2.3-a.", false}, {"1.2.3+", false}, {"1.2.3+a..b", false}, {"1.2.3+a_b", false}, {" 1.2.3", false}, {"1.2.3\n", false},
			{"1.2.3-rc.1\n", false}, {"latest", false}, {"-1.2.3", false},
		},
	},
	"RequireVPrefix": {
		rule: func() schema.Rule { return schema.Semver().RequireVPrefix() },
		cases: []versionCase{
			{"v1.30.2", true}, {"v1.30.2-rc.1+b5", true},
			{"1.30.2", false}, {"vv1.30.2", false}, {"v1.30", false}, {"v01.30.2", false}, {"", false}, {"v", false},
		},
	},
	"NoPrerelease": {
		rule: func() schema.Rule { return schema.Semver().NoPrerelease() },
		cases: []versionCase{
			{"1.30.2", true}, {"v1.30.2", true}, {"v1.30.2+b5", true},
			{"v1.30.2-rc.1", false}, {"1.30.2-k3s1", false}, {"1.30.2-rc.1+b5", false},
		},
	},
	"NoBuild": {
		rule: func() schema.Rule { return schema.Semver().NoBuild() },
		cases: []versionCase{
			{"1.30.2", true}, {"v1.30.2-rc.1", true},
			{"v1.30.2+b5", false}, {"1.30.2-rc.1+b5", false},
		},
	},
	"RequireVPrefix NoPrerelease NoBuild": {
		rule: func() schema.Rule { return schema.Semver().RequireVPrefix().NoPrerelease().NoBuild() },
		cases: []versionCase{
			{"v1.30.2", true}, {"v0.0.0", true},
			{"1.30.2", false}, {"v1.30.2-k3s1", false}, {"v1.30.2+b5", false}, {"v1.30", false}, {"v1.30.2.1", false}, {"v01.30.2", false},
		},
	},
	"RequireVPrefix Prerelease NoBuild": {
		rule: func() schema.Rule { return schema.Semver().RequireVPrefix().Prerelease(`k3s[0-9]+`).NoBuild() },
		cases: []versionCase{
			{"v1.30.2-k3s1", true}, {"v1.30.2-k3s12", true},
			{"v1.30.2", false}, {"1.30.2-k3s1", false}, {"v1.30.2-k3s", false}, {"v1.30.2-k3s1+b5", false}, {"v1.30.2-rc.1", false},
			{"v1.30.2-k3s1.1", false}, {"v1.30.2-xk3s1", false}, {"v1.30.2-", false},
		},
	},
	"RequireVPrefix NoPrerelease Build": {
		rule: func() schema.Rule { return schema.Semver().RequireVPrefix().NoPrerelease().Build(`k0s\.[0-9]+`) },
		cases: []versionCase{
			{"v1.30.2+k0s.0", true}, {"v1.34.3+k0s.12", true},
			{"v1.30.2", false}, {"v1.30.2+foo", false}, {"v1.30.2+k0s.", false}, {"v1.30.2-rc.1+k0s.0", false}, {"1.30.2+k0s.0", false},
			{"v1.30.2+k0s.0.1", false}, {"v1.30.2+xk0s.0", false},
		},
	},
	"Build with a prerelease allowed": {
		rule: func() schema.Rule { return schema.Semver().Build(`k0s\.[0-9]+`) },
		cases: []versionCase{
			{"1.30.2+k0s.0", true}, {"v1.30.2-rc.1+k0s.0", true},
			{"1.30.2", false}, {"1.30.2-rc.1", false}, {"1.30.2-rc.1+foo", false},
		},
	},
	"Prerelease with an alternation": {
		rule: func() schema.Rule { return schema.Semver().Prerelease(`alpha|beta`) },
		cases: []versionCase{
			{"1.0.0-alpha", true}, {"v1.0.0-beta+b1", true},
			{"1.0.0", false}, {"1.0.0-alpha1", false}, {"1.0.0-rc", false}, {"beta", false},
		},
	},
}

func patternOf(t *testing.T, rule schema.Rule) string {
	t.Helper()
	s := &spec{}
	rules := schema.For(s, schema.Field(&s.Name, rule))
	if err := rules.Validate(); err != nil {
		t.Fatalf("Validate() = %v", err)
	}

	return rules.Fields()[0].Constraints().Pattern
}

func TestSemverAcceptsAndRefusesVersionsPerVariant(t *testing.T) {
	for name, variant := range semverVariants {
		t.Run(name, func(t *testing.T) {
			re := regexp.MustCompile(patternOf(t, variant.rule()))
			for _, c := range variant.cases {
				if got := re.MatchString(c.version); got != c.valid {
					t.Errorf("%q matched = %v, want %v", c.version, got, c.valid)
				}
			}
		})
	}
}

func TestSemverWritesOneCombinedPatternIntoTheConstraints(t *testing.T) {
	got := patternOf(t, schema.Semver().RequireVPrefix().Prerelease(`k3s[0-9]+`).NoBuild())

	want := `^v(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)-(?:k3s[0-9]+)$`
	if got != want {
		t.Fatalf("pattern = %s, want %s", got, want)
	}
}

func TestSemverOnAFieldThatIsNotAStringFailsValidate(t *testing.T) {
	s := &spec{}

	err := schema.For(s, schema.Field(&s.Replicas, schema.Semver().RequireVPrefix())).Validate()

	if err == nil || !strings.Contains(err.Error(), "Semver().RequireVPrefix() needs a string, field is int32") {
		t.Fatalf("Validate() = %v", err)
	}
}

func TestSemverBuildErrors(t *testing.T) {
	tests := map[string]struct {
		rules []schema.Rule
		want  string
	}{
		"no prerelease together with a prerelease": {
			[]schema.Rule{schema.Semver().NoPrerelease().Prerelease(`rc`)}, "NoPrerelease and Prerelease exclude each other",
		},
		"prerelease that does not compile": {
			[]schema.Rule{schema.Semver().Prerelease(`(k3s`)}, "Prerelease(\"(k3s\") is not a valid regular expression",
		},
		"prerelease with its own anchors": {
			[]schema.Rule{schema.Semver().Prerelease(`^k3s[0-9]+$`)}, "takes the part after the dash, without ^ or $",
		},
		"prerelease with an anchor in the middle": {
			[]schema.Rule{schema.Semver().Prerelease(`rc|^beta`)}, "takes the part after the dash, without ^ or $",
		},
		"build with an end anchor in the middle": {
			[]schema.Rule{schema.Semver().Build(`k0s$|b5`)}, "takes the part after the plus, without ^ or $",
		},
		"empty prerelease": {
			[]schema.Rule{schema.Semver().Prerelease(``)}, "Prerelease needs a pattern",
		},
		"empty build": {
			[]schema.Rule{schema.Semver().Build(``)}, "Build needs a pattern",
		},
		"no build together with a build": {
			[]schema.Rule{schema.Semver().NoBuild().Build(`k0s`)}, "NoBuild and Build exclude each other",
		},
		"build that does not compile": {
			[]schema.Rule{schema.Semver().Build(`(k0s`)}, "Build(\"(k0s\") is not a valid regular expression",
		},
		"build with its own anchors": {
			[]schema.Rule{schema.Semver().Build(`^k0s\.[0-9]+$`)}, "takes the part after the plus, without ^ or $",
		},
		"pattern twice": {
			[]schema.Rule{schema.Pattern("^a"), schema.Pattern("b$")}, "name: pattern declared twice: Pattern(\"b$\")",
		},
		"pattern then semver": {
			[]schema.Rule{schema.Pattern("^a"), schema.Semver()}, "name: pattern declared twice: Semver()",
		},
		"semver then pattern": {
			[]schema.Rule{schema.Semver(), schema.Pattern("^a")}, "name: pattern declared twice: Pattern(\"^a\")",
		},
		"semver twice": {
			[]schema.Rule{schema.Semver(), schema.Semver().NoBuild()}, "name: pattern declared twice: Semver().NoBuild()",
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			s := &spec{}

			err := schema.For(s, schema.Field(&s.Name, tt.rules...)).Validate()

			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("Validate() = %v, want it to contain %q", err, tt.want)
			}
		})
	}
}

func TestOnePatternPerFieldStaysValidAcrossFields(t *testing.T) {
	s := &spec{}

	err := schema.For(s,
		schema.Field(&s.Name, schema.Pattern("^a")),
		schema.Field(&s.Region, schema.Semver()),
	).Validate()

	if err != nil {
		t.Fatalf("Validate() = %v", err)
	}
}

func TestSemverAcceptsAnEscapedDollarInAPart(t *testing.T) {
	s := &spec{}

	err := schema.For(s, schema.Field(&s.Name, schema.Semver().Prerelease(`x\$`))).Validate()

	if err != nil {
		t.Fatalf("Validate() = %v", err)
	}
}
