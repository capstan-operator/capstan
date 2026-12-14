package operator

import (
	"context"
	"errors"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/capstan-operator/capstan/console"
	"github.com/capstan-operator/capstan/scaffold"
)

type makeResource struct{}

func (makeResource) Name() string { return "make:resource" }

func (makeResource) Description() string {
	return "Create a resource: API types, controller, factory and tests"
}

func (m makeResource) Run(ctx context.Context, c *console.Console) error {
	return runBuiltin(ctx, c, m)
}

type resourceFlags struct{ group, version, short, field string }

func (m makeResource) command(ctx context.Context, c *console.Console) *cobra.Command {
	var f resourceFlags
	cmd := &cobra.Command{
		Use:   "make:resource NAME",
		Short: m.Description(),
		Args:  exactArgs(1, "expected exactly one name"),
	}
	fs := cmd.Flags()
	fs.StringVar(&f.group, "group", "", "API group, default the group of api/VERSION/groupversion.go, else asked")
	fs.StringVar(&f.version, "version", "", "API version, such as v1 or v1alpha1, default the only version of the project, else v1")
	fs.StringVar(&f.short, "short", "", "short name for kubectl")
	fs.StringVar(&f.field, "field", "", "name of the spec field that the reconcile copies into the status, default message")
	cmd.RunE = func(_ *cobra.Command, args []string) error {
		return m.execute(ctx, c, args[0], f)
	}

	return cmd
}

func (makeResource) execute(ctx context.Context, c *console.Console, kind string, f resourceFlags) error {
	group, version, short, field := f.group, f.version, f.short, f.field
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

type makeSettings struct{}

func (makeSettings) Name() string { return "make:settings" }

func (makeSettings) Description() string {
	return "Create a cluster-scoped kind that an admin edits while the operator runs"
}

func (m makeSettings) Run(ctx context.Context, c *console.Console) error {
	return runBuiltin(ctx, c, m)
}

func (m makeSettings) command(ctx context.Context, c *console.Console) *cobra.Command {
	var group, version string
	cmd := &cobra.Command{
		Use:   "make:settings NAME",
		Short: m.Description(),
		Args:  exactArgs(1, "expected exactly one name"),
		RunE: func(_ *cobra.Command, args []string) error {
			return m.execute(c, args[0], group, version)
		},
	}
	fs := cmd.Flags()
	fs.StringVar(&group, "group", "", "API group, default the group of api/VERSION/groupversion.go")
	fs.StringVar(&version, "version", "", "API version, such as v1, default the only version of the project, else v1")

	return cmd
}

func (makeSettings) execute(c *console.Console, kind, group, version string) error {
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

type makeVersion struct{}

func (makeVersion) Name() string { return "make:version" }

func (makeVersion) Description() string {
	return "Add a version of a kind: a copy of the newest one, conversion functions and a round-trip test"
}

func (m makeVersion) Run(ctx context.Context, c *console.Console) error {
	return runBuiltin(ctx, c, m)
}

func (m makeVersion) command(_ context.Context, c *console.Console) *cobra.Command {
	return &cobra.Command{
		Use:   "make:version VERSION KIND",
		Short: m.Description(),
		Args:  exactArgs(2, "expected a version and a kind"),
		RunE: func(_ *cobra.Command, args []string) error {
			return m.execute(c, args[0], args[1])
		},
	}
}

func (makeVersion) execute(c *console.Console, from, kind string) error {
	root, err := os.Getwd()
	if err != nil {
		return err
	}
	version, err := scaffold.NewVersion(root, from, kind)
	if err != nil {
		return err
	}
	if _, err := version.Generate(root); err != nil {
		return err
	}
	c.Linef("Version %s created. Move controllers/%s to %s when you need its new fields.", version.To, strings.ToLower(version.Kind), version.To)

	return nil
}
