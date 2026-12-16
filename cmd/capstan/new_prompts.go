package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/capstan-operator/capstan/console"
	"github.com/capstan-operator/capstan/internal/diag"
	"github.com/capstan-operator/capstan/internal/terminal"
	"github.com/capstan-operator/capstan/internal/ui"
	"github.com/capstan-operator/capstan/scaffold"
)

const (
	moduleHint = "github.com/capstan-operator/"
	groupHint  = ".capstan-operator.github.io"
)

type newFlags struct {
	module, group, resource *string
	cluster                 *bool
}

type newAnswers struct {
	module, group, resource string
	cluster                 bool
}

func newFlagsOf(cmd *cobra.Command) newFlags {
	var f newFlags
	fs := cmd.Flags()
	if fs.Changed("module") {
		f.module = new(fs.Lookup("module").Value.String())
	}
	if fs.Changed("group") {
		f.group = new(fs.Lookup("group").Value.String())
	}
	if fs.Changed("resource") {
		f.resource = new(fs.Lookup("resource").Value.String())
	}
	if fs.Changed("kind") {
		cluster, _ := fs.GetBool("kind")
		f.cluster = &cluster
	}

	return f
}

func declareNewFlags(cmd *cobra.Command) {
	fs := cmd.Flags()
	fs.String("module", "", "Go module path, defaults to github.com/capstan-operator/<name>")
	fs.String("group", "", "API group, defaults to <name>.capstan-operator.github.io")
	fs.String("resource", "", "kind of a first resource to create, such as Widget")
	fs.Bool("kind", false, "create the kind cluster")
}

func interactiveTerminal() bool {
	return !automated(os.Getenv) && terminal.IsTerminal(os.Stdin) && terminal.IsTerminal(os.Stdout)
}

type question struct {
	title, placeholder, fallback string
}

func (f newFlags) resolve(ctx context.Context, c *console.Console, name string, interactive bool) (newAnswers, error) {
	var a newAnswers
	var err error
	if a.module, err = textAnswer(ctx, c, f.module, interactive, question{"Go module path", moduleHint + name, moduleHint + name}, checkModule); err != nil {
		return a, err
	}
	if a.group, err = textAnswer(ctx, c, f.group, interactive, question{"API group", name + groupHint, name + groupHint}, checkGroup); err != nil {
		return a, err
	}
	checkKind := func(kind string) error {
		if kind == "" {
			return nil
		}

		return checkResource(kind, a.group)
	}
	if a.resource, err = textAnswer(ctx, c, f.resource, interactive, question{"First resource kind, empty to skip", "Widget", ""}, checkKind); err != nil {
		return a, err
	}
	if a.cluster, err = clusterAnswer(ctx, c, f.cluster, interactive, name); err != nil {
		return a, err
	}

	return a, nil
}

func textAnswer(ctx context.Context, c *console.Console, flag *string, interactive bool, q question, check func(string) error) (string, error) {
	if flag != nil {
		return *flag, check(*flag)
	}
	if !interactive {
		return q.fallback, nil
	}
	if r := ui.Current(); r != nil {
		return r.Ask(ctx, q.title, q.placeholder, q.fallback, func(answer string) error { return explain(check(answer)) })
	}

	return c.Ask(ctx, q.title, console.Default(q.fallback), console.Validate(func(answer string) error {
		return explain(check(answer))
	}))
}

func explain(err error) error {
	d, ok := errors.AsType[*diag.Diagnostic](err)
	if !ok {
		return err
	}
	text := d.Message
	if len(d.Helps) > 0 {
		text += ". " + strings.ToUpper(d.Helps[0][:1]) + d.Helps[0][1:]
	}

	return errors.New(text)
}

func checkResource(kind, group string) error {
	_, err := scaffold.NewResourceWithVersion(kind, group, "v1", "")

	return err
}

func clusterAnswer(ctx context.Context, c *console.Console, flag *bool, interactive bool, name string) (bool, error) {
	create := false
	switch {
	case flag != nil:
		create = *flag
	case interactive:
		var err error
		if create, err = ui.Confirm(ctx, c, "Create the kind cluster "+name+" now?", false); err != nil {
			return false, err
		}
	}
	if create {
		return true, requireKind()
	}

	return false, nil
}

const beforeYouStartURL = "https://capstan-operator.github.io/docs/0.x/installation/#before-you-start"

func requireGo() error {
	if _, err := exec.LookPath("go"); err != nil {
		return &diag.Diagnostic{
			Message: "Go is not installed",
			Helps:   []string{"see " + beforeYouStartURL},
		}
	}

	return nil
}

func requireKind() error {
	if _, err := exec.LookPath("kind"); err != nil {
		return &diag.Diagnostic{
			Message: "kind is not installed",
			Notes:   []string{"capstan new needs the kind command to create the cluster"},
			Helps:   []string{"install kind from https://kind.sigs.k8s.io, or leave out --kind and create the cluster later"},
		}
	}

	return nil
}

func createCluster(c *console.Console, dir string) error {
	if err := os.MkdirAll(filepath.Join(dir, "bin"), 0o755); err != nil {
		return err
	}
	var out []byte
	err := ui.Step(c, "Creating the kind cluster "+dir, func() (err error) {
		cmd := exec.Command("kind", "create", "cluster", "--name", filepath.Base(dir), "--config", "kind.yaml", "--kubeconfig", "bin/kubeconfig")
		cmd.Dir = dir
		out, err = cmd.CombinedOutput()

		return err
	})
	if err != nil {
		return &diag.Diagnostic{
			Message: "kind could not create the cluster",
			Cause:   fmt.Errorf("%w:\n%s", err, strings.TrimRight(string(out), "\n")),
			Helps:   []string{"check that Docker is running, then run the kind command from the next steps"},
		}
	}

	return nil
}

func newCommand(code *int) *cobra.Command {
	cmd := &cobra.Command{
		GroupID: cliGroup,
		Use:     "new <name>",
		Short:   "Create a project",
		Long: `Create a project from the starter, resolve its modules and build it.

On a terminal, it asks for the Go module path, the API group, a first resource
and whether to create the kind cluster. A flag skips its question. Without a
terminal, or with CI set, it never asks: it takes the flags, else the defaults.`,
		Example: `  capstan new hello-world
  capstan new hello-world --module=github.com/acme/hello-world --group=hello.acme.io --resource=Greeting --kind`,
		Args: cobra.ArbitraryArgs,
	}
	declareNewFlags(cmd)
	cmd.Run = func(cmd *cobra.Command, args []string) {
		*code = newProject(args, newFlagsOf(cmd), stdio(), interactiveTerminal())
	}

	return cmd
}
