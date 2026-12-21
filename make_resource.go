package operator

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/capstan-operator/capstan/console"
	"github.com/capstan-operator/capstan/internal/diag"
	"github.com/capstan-operator/capstan/scaffold"
)

type makeResource struct{}

func (makeResource) Name() string { return "make:resource" }

func (makeResource) Description() string { return "Create a resource" }

func (m makeResource) Run(ctx context.Context, c *console.Console) error {
	return runBuiltin(ctx, c, m)
}

type resourceFlags struct{ group, version, short, field string }

func (m makeResource) command(ctx context.Context, c *console.Console) *cobra.Command {
	var f resourceFlags
	cmd := &cobra.Command{
		Use:   "make:resource NAME",
		Short: m.Description(),
		Long:  "Create a resource: API types, controller, factory and tests.",
		Example: `  capstan make:resource Greeting
  capstan make:resource Greeting --group=hello.example.com --short=greet --version=v1alpha1`,
		Args: exactArgs(1, "expected exactly one name"),
	}
	fs := cmd.Flags()
	fs.StringVar(&f.group, "group", "", "API group, defaults to the group of api/VERSION/groupversion.go, else asked")
	fs.StringVar(&f.version, "version", "", "API version, such as v1 or v1alpha1, defaults to the only version of the project, else v1")
	fs.StringVar(&f.short, "short", "", "short name for kubectl")
	fs.StringVar(&f.field, "field", "", "spec field that the reconcile copies into the status, defaults to message")
	cmd.RunE = func(_ *cobra.Command, args []string) error {
		return m.execute(ctx, c, args[0], f)
	}

	return cmd
}

func (makeResource) execute(ctx context.Context, c *console.Console, kind string, f resourceFlags) error {
	root, resource, err := newResource(ctx, c, f.group, f.version, func(group, version string) (scaffold.Resource, error) {
		resource, err := scaffold.NewResource(kind, group, version, f.short)
		if err != nil {
			return resource, err
		}

		return resource.WithField(f.field)
	})
	if err != nil {
		return err
	}
	written, err := resource.Generate(root)
	if err != nil {
		return err
	}
	reportChanges(c, written, "run capstan build")

	return nil
}

func newResource(ctx context.Context, c *console.Console, group, version string, build func(group, version string) (scaffold.Resource, error)) (string, scaffold.Resource, error) {
	root, err := os.Getwd()
	if err != nil {
		return "", scaffold.Resource{}, err
	}
	if version, err = scaffold.ResolveVersion(root, version); err != nil {
		return "", scaffold.Resource{}, err
	}
	if strings.TrimSpace(group) == "" {
		if group, err = resolveGroup(ctx, c, root, version); err != nil {
			return "", scaffold.Resource{}, err
		}
	}
	resource, err := build(group, version)
	if err != nil {
		return "", scaffold.Resource{}, err
	}
	resource.Module, err = scaffold.ModulePath(root)

	return root, resource, err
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
		return "", &diag.Diagnostic{
			Message: "--group is required",
			Notes:   []string{"the project has no api/" + version + "/groupversion.go to read the group from, and there is no terminal to ask"},
			Helps:   []string{"pass a group such as --group=db.acme.io"},
		}
	}

	return c.Ask(ctx, "API group, such as db.acme.io", console.Required())
}

type makeSettings struct{}

func (makeSettings) Name() string { return "make:settings" }

func (makeSettings) Description() string { return "Create a settings kind" }

func (m makeSettings) Run(ctx context.Context, c *console.Console) error {
	return runBuiltin(ctx, c, m)
}

func (m makeSettings) command(ctx context.Context, c *console.Console) *cobra.Command {
	var group, version string
	cmd := &cobra.Command{
		Use:   "make:settings NAME",
		Short: m.Description(),
		Long:  "Create a cluster-scoped kind that an admin edits while the operator runs.",
		Example: `  capstan make:settings Limits
  capstan make:settings Limits --group=hello.example.com --version=v1`,
		Args: exactArgs(1, "expected exactly one name"),
		RunE: func(_ *cobra.Command, args []string) error {
			return m.execute(ctx, c, args[0], group, version)
		},
	}
	fs := cmd.Flags()
	fs.StringVar(&group, "group", "", "API group, defaults to the group of api/VERSION/groupversion.go")
	fs.StringVar(&version, "version", "", "API version, such as v1, defaults to the only version of the project, else v1")

	return cmd
}

func (makeSettings) execute(ctx context.Context, c *console.Console, kind, group, version string) error {
	root, settings, err := newResource(ctx, c, group, version, func(group, version string) (scaffold.Resource, error) {
		return scaffold.NewSettings(kind, group, version)
	})
	if err != nil {
		return err
	}
	written, err := settings.GenerateSettings(root)
	if err != nil {
		return err
	}
	reportChanges(c, written, "run capstan build")

	return nil
}

type makeVersion struct{}

func (makeVersion) Name() string { return "make:version" }

func (makeVersion) Description() string { return "Add a version of a kind" }

func (m makeVersion) Run(ctx context.Context, c *console.Console) error {
	return runBuiltin(ctx, c, m)
}

func (m makeVersion) command(_ context.Context, c *console.Console) *cobra.Command {
	return &cobra.Command{
		Use:     "make:version VERSION KIND",
		Short:   m.Description(),
		Long:    "Add a version of a kind: a copy of the newest one, conversion functions and a round-trip test.",
		Example: `  capstan make:version v1beta1 Greeting`,
		Args:    exactArgs(2, "expected a version and a kind"),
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
	written, err := version.Generate(root)
	if err != nil {
		return err
	}
	reportChanges(c, written, fmt.Sprintf("move controllers/%s to %s when you need its new fields", strings.ToLower(version.Kind), version.To))

	return nil
}

func reportChanges(c *console.Console, changes []scaffold.Change, next string) {
	for _, change := range changes {
		verb := "created"
		if change.Updated {
			verb = "updated"
		}
		c.Successf("%s %s", verb, change.Path)
	}
	c.Infof("Next: %s", next)
}
