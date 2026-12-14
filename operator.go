package operator

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	rbacv1 "k8s.io/api/rbac/v1"

	"github.com/capstan-operator/capstan/console"
	"github.com/capstan-operator/capstan/internal/diag"
	"github.com/capstan-operator/capstan/schedule"
)

// Options describes an operator. The same value boots the binary and the tests.
type Options struct {
	Name        string
	Group       string
	Services    func(env *Env, app *App) any
	Configure   func(cfg *Config)
	Controllers func(c *Router, cfg *Config)
	Commands    []Command
	Permissions []rbacv1.PolicyRule
	Schedule    func(ctx context.Context, s *schedule.Schedule)
}

// Command is a console command.
type Command interface {
	Name() string
	Description() string
	Run(ctx context.Context, c *console.Console) error
}

// Run executes the command named in os.Args and exits with its status.
func Run(opts Options) {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := Execute(ctx, opts, os.Args[1:], os.Stdin, os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

// Execute runs one command with the given streams and returns its exit status.
func Execute(ctx context.Context, opts Options, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	c := console.New(stdin, stdout, stderr)
	ctx, err := Boot(ctx, opts)
	if err != nil {
		diag.Render(stderr, fmt.Errorf("cannot start: %w", err), diag.Color(stderr))
		return 1
	}

	commands := commandsOf(opts)
	if _, named := find(commands, "list"); len(args) == 0 || (args[0] == "list" && !named) {
		listCommands(c, commands)
		return 0
	}

	cmd, ok := find(commands, args[0])
	if !ok {
		diag.Render(stderr, fmt.Errorf("unknown command %q", args[0]), diag.Color(stderr))
		return 1
	}
	c.Args = args[1:]

	return exitCode(c, stderr, cmd.Run(ctx, c))
}

func exitCode(c *console.Console, stderr io.Writer, err error) int {
	if err == nil {
		return 0
	}
	if errors.Is(err, flag.ErrHelp) {
		return 0
	}
	if help, ok := errors.AsType[*helpRequested](err); ok {
		c.Line(help.text)
		return 0
	}
	if exit, ok := errors.AsType[*console.ExitError](err); ok {
		if exit.Err != nil {
			diag.Render(stderr, exit.Err, diag.Color(stderr))
		}
		return exit.Code
	}
	diag.Render(stderr, err, diag.Color(stderr))

	return 1
}

func listCommands(c *console.Console, commands []Command) {
	rows := make([][]string, len(commands))
	for i, cmd := range commands {
		rows[i] = []string{cmd.Name(), cmd.Description()}
	}
	c.Table([]string{"Command", "Description"}, rows)
}

func find(commands []Command, name string) (Command, bool) {
	for _, cmd := range commands {
		if cmd.Name() == name {
			return cmd, true
		}
	}

	return nil, false
}

func commandsOf(opts Options) []Command {
	return append(
		[]Command{about{opts}, build{opts}, explain{opts}, install{opts}, makeResource{}, makeSettings{}, makeVersion{}, migrateStorage{opts}, run{opts}, scheduleList{opts}},
		opts.Commands...,
	)
}
