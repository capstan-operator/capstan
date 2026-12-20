package scaffold

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"k8s.io/apimachinery/pkg/version"

	"github.com/capstan-operator/capstan/internal/diag"
)

const settingsSuffix = "Settings"

var settingsFiles = []stub{
	{"groupversion.go.tmpl", func(r Resource) string { return r.apiDir() + "/groupversion.go" }},
	{"settings.go.tmpl", func(r Resource) string { return r.apiDir() + "/" + r.Lower() + ".go" }},
}

// NewSettings validates the names of a settings kind. An empty group is read from the groupversion.go under root.
func NewSettings(root, kind, group, apiVersion string) (Resource, error) {
	if !strings.HasSuffix(kind, settingsSuffix) || kind == settingsSuffix {
		return Resource{}, refuse(
			fmt.Sprintf("kind %q must end in %s and name what it configures, such as Postgres%s", kind, settingsSuffix, settingsSuffix),
			fmt.Sprintf("run `capstan make:settings <What>%s`, such as Postgres%s", settingsSuffix, settingsSuffix),
		)
	}
	apiVersion, err := ResolveVersion(root, apiVersion)
	if err != nil {
		return Resource{}, err
	}
	if group == "" {
		known, err := GroupOf(root, apiVersion)
		if err != nil {
			return Resource{}, err
		}
		group = known
	}

	module, err := ModulePath(root)
	if err != nil {
		return Resource{}, err
	}
	settings, err := NewResourceWithVersion(kind, group, apiVersion, "")
	settings.Module = module

	return settings, err
}

// ResolveVersion returns requested when set. Otherwise it returns the only API version under root, v1 when there is none, and an error that lists the versions when there are several.
func ResolveVersion(root, requested string) (string, error) {
	if requested != "" {
		return requested, nil
	}
	found := existingVersions(root)
	switch len(found) {
	case 0:
		return defaultVersion, nil
	case 1:
		return found[0], nil
	}

	return "", refuse(
		fmt.Sprintf("the project has several API versions (%s): pass --version", strings.Join(found, ", ")),
		"pass one of them, such as --version="+found[len(found)-1],
	)
}

func existingVersions(root string) []string {
	dirs, _ := os.ReadDir(filepath.Join(root, "api"))
	var found []string
	for _, d := range dirs {
		if _, err := os.Stat(filepath.Join(root, "api", d.Name(), "groupversion.go")); err == nil && versionName.MatchString(d.Name()) {
			found = append(found, d.Name())
		}
	}
	slices.SortFunc(found, version.CompareKubeAwareVersionStrings)

	return found
}

var ErrNoGroupVersion = errors.New("no group is declared yet")

// GroupOf reads the group declared in the groupversion.go of apiVersion under root. A missing file gives ErrNoGroupVersion.
func GroupOf(root, apiVersion string) (string, error) {
	path := Resource{Version: apiVersion}.apiDir() + "/groupversion.go"
	src, err := os.ReadFile(filepath.Join(root, path))
	if errors.Is(err, os.ErrNotExist) {
		return "", &diag.Diagnostic{
			Message: "cannot tell the API group",
			Cause:   fmt.Errorf("%s does not exist: %w", path, ErrNoGroupVersion),
			Helps:   []string{"pass a group such as --group=db.acme.io", "or run `capstan make:resource <Name>` first, which creates " + path},
		}
	}
	if err != nil {
		return "", err
	}
	m := groupDeclaration.FindSubmatch(src)
	if m == nil {
		return "", refuse(fmt.Sprintf("%s declares no group, pass --group", path), "pass a group such as --group=db.acme.io")
	}

	return string(m[1]), nil
}

// GenerateSettings writes the API file of the settings kind under root and returns the files it wrote, relative to root.
func (r Resource) GenerateSettings(root string) ([]Change, error) {
	files, err := r.renderStubs(settingsFiles)
	if err != nil {
		return nil, err
	}
	if files, err = r.keepGroupVersion(root, files); err != nil {
		return nil, err
	}
	if err := refuseExisting(root, files); err != nil {
		return nil, err
	}
	bootstrap, err := r.registerKind(root)
	if err != nil {
		return nil, err
	}
	written, err := writeAll(root, files)
	if err == nil {
		err = os.WriteFile(filepath.Join(root, bootstrapFile), bootstrap, 0o644)
	}
	if err != nil {
		return nil, errors.Join(err, remove(root, written))
	}

	return append(created(written), Change{Path: bootstrapFile, Updated: true}), nil
}
