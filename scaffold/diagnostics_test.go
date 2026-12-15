package scaffold

import (
	"bytes"
	"regexp"
	"testing"

	"github.com/gkampitakis/go-snaps/snaps"

	"github.com/capstan-operator/capstan/internal/diag"
)

var tempRoot = regexp.MustCompile(`\S*/\d{3}/`)

func renderedError(t *testing.T, err error) string {
	t.Helper()
	if err == nil {
		t.Fatal("error = nil, want a diagnostic")
	}
	var out bytes.Buffer
	diag.Render(&out, err, false)

	return tempRoot.ReplaceAllString(out.String(), "<root>/")
}

func TestMakeResourceRefusesBadInputWithAHelpLine(t *testing.T) {
	cases := map[string]func() error{
		"a kind with a dash": func() error {
			_, err := NewResource("bad-name", "db.acme.io", "")
			return err
		},
		"a bad kind and a bad group together": func() error {
			_, err := NewResource("bad-name", "acme", "")
			return err
		},
		"a bad version": func() error {
			_, err := NewResourceWithVersion("Widget", "db.acme.io", "one", "")
			return err
		},
		"a bad short name": func() error {
			_, err := NewResource("Widget", "db.acme.io", "W_D")
			return err
		},
		"a kind that is a Go keyword": func() error {
			_, err := NewResource("Func", "db.acme.io", "")
			return err
		},
		"a short name equal to the kind": func() error {
			_, err := NewResource("Widget", "db.acme.io", "widget")
			return err
		},
		"a field that is a Go keyword": func() error {
			_, err := database(t).WithField("type")
			return err
		},
		"a field with a capital first letter": func() error {
			_, err := database(t).WithField("Greet")
			return err
		},
		"a file that already exists": func() error {
			root := project(t, emptyControllers)
			if _, err := database(t).Generate(root); err != nil {
				t.Fatal(err)
			}
			_, err := database(t).Generate(root)
			return err
		},
		"a controllers file without a Controllers function": func() error {
			_, err := database(t).Generate(project(t, "package controllers\n"))
			return err
		},
		"a controllers file that does not parse": func() error {
			_, err := database(t).Generate(project(t, "package controllers\nfunc {"))
			return err
		},
		"a groupversion file with another group": func() error {
			root := project(t, emptyControllers)
			write(t, root, "api/v1/groupversion.go", groupVersion)
			r, err := NewResource("Widget", "other.acme.io", "")
			if err != nil {
				t.Fatal(err)
			}
			_, err = r.Generate(root)
			return err
		},
	}
	for name, run := range cases {
		t.Run(name, func(t *testing.T) {
			snaps.WithConfig(snaps.Raw()).MatchSnapshot(t, renderedError(t, run()))
		})
	}
}

func TestMakeSettingsRefusesBadInputWithAHelpLine(t *testing.T) {
	cases := map[string]func() error{
		"a kind that does not end in Settings": func() error {
			_, err := NewSettings(project(t, emptyControllers), "Postgres", "db.acme.io", "v1")
			return err
		},
		"a project with several API versions": func() error {
			root := project(t, emptyControllers)
			write(t, root, "api/v1/groupversion.go", groupVersion)
			write(t, root, "api/v2/groupversion.go", groupVersion)
			_, err := NewSettings(root, "CacheSettings", "", "")
			return err
		},
		"a project without a group to read": func() error {
			_, err := NewSettings(t.TempDir(), "CacheSettings", "", "v1")
			return err
		},
	}
	for name, run := range cases {
		t.Run(name, func(t *testing.T) {
			snaps.WithConfig(snaps.Raw()).MatchSnapshot(t, renderedError(t, run()))
		})
	}
}

func TestMakeVersionRefusesBadInputWithAHelpLine(t *testing.T) {
	cases := map[string]func() error{
		"a kind that the operator does not have": func() error {
			_, err := NewVersion(projectWithADatabase(t), "v2", "Nope")
			return err
		},
		"a version that is not newer": func() error {
			_, err := NewVersion(projectWithADatabase(t), "v1", "Database")
			return err
		},
		"a bad version and a bad kind together": func() error {
			_, err := NewVersion(projectWithADatabase(t), "two", "bad-name")
			return err
		},
		"a folder without an api folder": func() error {
			_, err := NewVersion(project(t, emptyControllers), "v2", "Database")
			return err
		},
		"a folder without a go.mod": func() error {
			_, err := NewVersion(t.TempDir(), "v2", "Database")
			return err
		},
	}
	for name, run := range cases {
		t.Run(name, func(t *testing.T) {
			snaps.WithConfig(snaps.Raw()).MatchSnapshot(t, renderedError(t, run()))
		})
	}
}
