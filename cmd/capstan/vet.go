package main

import (
	"cmp"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"

	"github.com/spf13/cobra"
	"golang.org/x/tools/go/analysis/checker"
	"golang.org/x/tools/go/packages"

	"github.com/capstan-operator/capstan/internal/diag"
	"github.com/capstan-operator/capstan/vet"
)

const vetLoadMode = packages.NeedName | packages.NeedFiles | packages.NeedCompiledGoFiles |
	packages.NeedImports | packages.NeedDeps | packages.NeedTypes | packages.NeedSyntax |
	packages.NeedTypesInfo | packages.NeedTypesSizes | packages.NeedModule

type finding struct {
	file    string
	line    int
	column  int
	message string
}

func newVetCommand(packages *[]string, run func()) *cobra.Command {
	*packages = nil
	cmd := &cobra.Command{
		Use:   "vet [packages]",
		Short: "Check the operator code against the rules of Capstan",
		Long: `Check that handlers write through the Result, read the clock from the request, read through the request, start no goroutine and print no Secret value.
The packages default to ./... and the exit code is 1 when a rule is broken.`,
		Example: `  capstan vet
  capstan vet ./controllers/...`,
		Run: func(*cobra.Command, []string) { run() },
	}
	cmd.Args = func(_ *cobra.Command, args []string) error {
		*packages = args

		return nil
	}
	cmd.SetFlagErrorFunc(func(cmd *cobra.Command, err error) error {
		return usageExit(diag.Usage(err.Error(), usageOf(cmd)))
	})

	return cmd
}

func vetCommand(code *int) *cobra.Command {
	var patterns []string
	cmd := newVetCommand(&patterns, func() { *code = runVetCommand(patterns) })
	cmd.GroupID = cliGroup

	return cmd
}

func runVetCommand(patterns []string) int {
	dir, err := os.Getwd()
	if err != nil {
		fail(err)
		return 1
	}
	if !inGoModule(dir) {
		fail(diag.NoGoModule(nil))
		return 1
	}
	code, err := runVet(dir, patterns, os.Stdout)
	if err != nil {
		fail(err)
		return 1
	}

	return code
}

func runVet(dir string, patterns []string, out io.Writer) (int, error) {
	if len(patterns) == 0 {
		patterns = []string{"./..."}
	}
	pkgs, err := packages.Load(&packages.Config{Mode: vetLoadMode, Dir: dir}, patterns...)
	if err != nil {
		return 0, err
	}
	for _, pkg := range pkgs {
		if len(pkg.Errors) > 0 {
			return 0, pkg.Errors[0]
		}
	}
	graph, err := checker.Analyze(vet.Analyzers(), pkgs, nil)
	if err != nil {
		return 0, err
	}
	var found []finding
	for _, act := range graph.Roots {
		if act.Err != nil {
			return 0, act.Err
		}
		for _, d := range act.Diagnostics {
			pos := act.Package.Fset.Position(d.Pos)
			file := pos.Filename
			if rel, err := filepath.Rel(dir, file); err == nil {
				file = rel
			}
			found = append(found, finding{file, pos.Line, pos.Column, d.Message})
		}
	}
	slices.SortFunc(found, func(a, b finding) int {
		return cmp.Or(cmp.Compare(a.file, b.file), cmp.Compare(a.line, b.line), cmp.Compare(a.column, b.column), cmp.Compare(a.message, b.message))
	})
	for _, f := range found {
		if _, err := fmt.Fprintf(out, "%s:%d:%d: %s\n", f.file, f.line, f.column, f.message); err != nil {
			return 0, err
		}
	}
	if len(found) > 0 {
		return 1, nil
	}

	return 0, nil
}
