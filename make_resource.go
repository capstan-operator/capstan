package operator

import (
	"context"
	"errors"
	"flag"
	"io"
	"os"
	"strings"

	"github.com/capstan-operator/capstan/console"
	"github.com/capstan-operator/capstan/internal/diag"
	"github.com/capstan-operator/capstan/scaffold"
)

type makeResource struct{}

func (makeResource) Name() string { return "make:resource" }

func (makeResource) Description() string {
	return "Create a resource: API types, controller, factory and tests"
}

func (makeResource) Run(ctx context.Context, c *console.Console) error {
	kind, group, version, short, field, err := parseResourceArgs(c.Args)
	if err != nil {
		return err
	}
	root, err := os.Getwd()
	if err != nil {
		return err
	}
	if version, err = scaffold.ResolveVersion(root, version); err != nil {
		return err
	}
	if strings.TrimSpace(group) == "" {
		if group, err = resolveGroup(ctx, c, root, version); err != nil {
			return err
		}
	}

	resource, err := scaffold.NewResourceWithVersion(kind, group, version, short)
	if err != nil {
		return err
	}
	if resource, err = resource.WithField(field); err != nil {
		return err
	}
	if resource.Module, err = scaffold.ModulePath(root); err != nil {
		return err
	}

	written, err := resource.Generate(root)
	if err != nil {
		return err
	}
	for _, path := range written {
		c.Successf("wrote %s", path)
	}

	return nil
}

func resolveGroup(ctx context.Context, c *console.Console, root, version string) (string, error) {
	group, err := scaffold.GroupOf(root, version)
	if err == nil {
		return group, nil
	}
	if !errors.Is(err, scaffold.ErrNoGroupVersion) {
		return "", err
	}
	if c.Input == nil {
		return "", errors.New("--group is required, such as --group=db.acme.io")
	}

	return c.Ask(ctx, "API group, such as db.acme.io", console.Required())
}

func parseResourceArgs(args []string) (kind, group, version, short, field string, err error) {
	const usage = "make:resource NAME [--group=GROUP] [--version=VERSION] [--short=SHORT] [--field=FIELD]"
	fs := flag.NewFlagSet("make:resource", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&group, "group", "", "API group, default the group of api/VERSION/groupversion.go, else asked")
	fs.StringVar(&version, "version", "", "API version, such as v1 or v1alpha1, default the only version of the project, else v1")
	fs.StringVar(&short, "short", "", "short name for kubectl")
	fs.StringVar(&field, "field", "", "name of the spec field that the reconcile copies into the status, default message")

	var positional []string
	for len(args) > 0 {
		if err := fs.Parse(args); err != nil {
			return "", "", "", "", "", flagError(fs, err, usage)
		}
		args = fs.Args()
		if len(args) > 0 {
			positional = append(positional, args[0])
			args = args[1:]
		}
	}

	if len(positional) != 1 {
		return "", "", "", "", "", diag.Usage("expected exactly one name", usage)
	}

	return positional[0], group, version, short, field, nil
}

type makeSettings struct{}

func (makeSettings) Name() string { return "make:settings" }

func (makeSettings) Description() string {
	return "Create a cluster-scoped kind that an admin edits while the operator runs"
}

func (makeSettings) Run(_ context.Context, c *console.Console) error {
	kind, group, version, err := parseSettingsArgs(c.Args)
	if err != nil {
		return err
	}
	root, err := os.Getwd()
	if err != nil {
		return err
	}
	settings, err := scaffold.NewSettings(root, kind, group, version)
	if err != nil {
		return err
	}
	written, err := settings.GenerateSettings(root)
	if err != nil {
		return err
	}
	for _, path := range written {
		c.Successf("wrote %s", path)
	}

	return nil
}

func parseSettingsArgs(args []string) (kind, group, version string, err error) {
	const usage = "make:settings NAME [--group=GROUP] [--version=VERSION]"
	fs := flag.NewFlagSet("make:settings", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&group, "group", "", "API group, default the group of api/VERSION/groupversion.go")
	fs.StringVar(&version, "version", "", "API version, such as v1, default the only version of the project, else v1")

	var positional []string
	for len(args) > 0 {
		if err := fs.Parse(args); err != nil {
			return "", "", "", flagError(fs, err, usage)
		}
		args = fs.Args()
		if len(args) > 0 {
			positional = append(positional, args[0])
			args = args[1:]
		}
	}
	if len(positional) != 1 {
		return "", "", "", diag.Usage("expected exactly one name", usage)
	}

	return positional[0], group, version, nil
}

type makeVersion struct{}

func (makeVersion) Name() string { return "make:version" }

func (makeVersion) Description() string {
	return "Add a version of a kind: a copy of the newest one, conversion functions and a round-trip test"
}

func (makeVersion) Run(_ context.Context, c *console.Console) error {
	const usage = "make:version VERSION KIND"
	fs := flag.NewFlagSet("make:version", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	if err := fs.Parse(c.Args); err != nil {
		return flagError(fs, err, usage)
	}
	if fs.NArg() != 2 {
		return diag.Usage("expected a version and a kind", usage)
	}
	root, err := os.Getwd()
	if err != nil {
		return err
	}
	version, err := scaffold.NewVersion(root, fs.Arg(0), fs.Arg(1))
	if err != nil {
		return err
	}
	if _, err := version.Generate(root); err != nil {
		return err
	}
	c.Linef("Version %s created. Move controllers/%s to %s when you need its new fields.", version.To, strings.ToLower(version.Kind), version.To)

	return nil
}
