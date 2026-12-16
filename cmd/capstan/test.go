package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/capstan-operator/capstan/console"
	"github.com/capstan-operator/capstan/internal/diag"
	"github.com/capstan-operator/capstan/internal/envtest"
	"github.com/capstan-operator/capstan/internal/ui"
)

const operatortestImport = `"github.com/capstan-operator/capstan/operatortest"`

type testOptions struct {
	filter   string
	parallel int
	coverage bool
	packages []string
	passed   []string
}

type goTestFunc func(ctx context.Context, dir string, env []string, args []string, stdout, stderr io.Writer) (int, error)

type testDeps struct {
	assets func(context.Context, envtest.Options) (string, error)
	goTest goTestFunc
	out    *console.Console
	env    []string
}

func newTestCommand(opts *testOptions, run func()) *cobra.Command {
	*opts = testOptions{}
	cmd := &cobra.Command{
		Use:   "test [packages] [-- go test arguments]",
		Short: "Run the tests",
		Long: `Run the tests of the project with the envtest binaries ready, and print a readable summary.
Pass arguments to go test after --.`,
		Example: `  capstan test
  capstan test ./controllers --filter=Greeting
  capstan test --coverage -- -race`,
		Args: func(cmd *cobra.Command, args []string) error {
			return usageExit(checkTestArguments(opts, cmd, args))
		},
		Run: func(*cobra.Command, []string) { run() },
	}
	cmd.SetFlagErrorFunc(func(cmd *cobra.Command, err error) error {
		return usageExit(diag.Usage(err.Error(), usageOf(cmd)))
	})
	fs := cmd.Flags()
	fs.StringVar(&opts.filter, "filter", "", "run only the tests that match this regular expression, as go test -run")
	fs.IntVar(&opts.parallel, "parallel", 0, "number of packages to test at the same time, as go test -p, defaults to the number of CPUs")
	fs.BoolVar(&opts.coverage, "coverage", false, "measure the coverage of each package")

	return cmd
}

func checkTestArguments(opts *testOptions, cmd *cobra.Command, args []string) error {
	if opts.parallel < 0 {
		return diag.Usage(fmt.Sprintf("--parallel %d is not a number of packages", opts.parallel), usageOf(cmd))
	}
	opts.packages, opts.passed = args, nil
	if dash := cmd.ArgsLenAtDash(); dash >= 0 {
		opts.packages, opts.passed = args[:dash], args[dash:]
	}

	return nil
}

func parseTestFlags(args []string) (testOptions, error) {
	var opts testOptions
	err := execute(newTestCommand(&opts, func() {}), args)

	return opts, err
}

func (o testOptions) goTestArgs() []string {
	args := []string{"test", "-json"}
	if o.filter != "" {
		args = append(args, "-run", o.filter)
	}
	if o.parallel > 0 {
		args = append(args, "-p", strconv.Itoa(o.parallel))
	}
	if o.coverage {
		args = append(args, "-cover")
	}
	packages := o.packages
	if len(packages) == 0 {
		packages = []string{"./..."}
	}
	args = append(args, packages...)

	return append(args, o.passed...)
}

func testCommand(code *int) *cobra.Command {
	var opts testOptions
	cmd := newTestCommand(&opts, func() { *code = runTestCommand(opts) })
	cmd.GroupID = cliGroup

	return cmd
}

func runTestCommand(opts testOptions) int {
	dir, err := os.Getwd()
	if err != nil {
		fail(err)
		return 1
	}
	if !inGoModule(dir) {
		fail(diag.NoGoModule(nil))
		return 1
	}
	deps := testDeps{assets: envtest.Assets, goTest: execGoTest, out: stdio(), env: os.Environ()}
	rail := ui.StartRail(deps.out)
	defer rail.Close()
	code, err := runTests(context.Background(), opts, dir, deps)
	if err != nil {
		rail.Close()
		fail(err)
		return 1
	}

	return code
}

func runTests(ctx context.Context, opts testOptions, dir string, deps testDeps) (int, error) {
	env := deps.env
	if usesOperatortest(dir) {
		assets, err := deps.assets(ctx, envtest.Options{OnDownload: func(version string) {
			ui.Infof(deps.out, "Downloading Kubernetes %s test binaries (once)", version)
		}})
		if err != nil {
			return 0, err
		}
		env = append(env[:len(env):len(env)], "KUBEBUILDER_ASSETS="+assets)
	}

	return streamTests(ctx, opts, dir, env, deps)
}

func usesOperatortest(dir string) bool {
	found := false
	_ = filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || found {
			return filepath.SkipDir
		}
		name := entry.Name()
		if entry.IsDir() {
			if path != dir && (name == "testdata" || name == "vendor" || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_")) {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(name, "_test.go") {
			data, err := os.ReadFile(path)
			found = err == nil && strings.Contains(string(data), operatortestImport)
		}

		return nil
	})

	return found
}

func execGoTest(ctx context.Context, dir string, env []string, args []string, stdout, stderr io.Writer) (int, error) {
	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.Dir, cmd.Env = dir, env
	cmd.Stdout, cmd.Stderr = stdout, stderr
	err := cmd.Run()
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		return exit.ExitCode(), nil
	}

	return 0, err
}

func inGoModule(dir string) bool {
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return false
		}
		dir = parent
	}
}
