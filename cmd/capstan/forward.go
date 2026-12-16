package main

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"golang.org/x/mod/modfile"

	"github.com/capstan-operator/capstan/internal/diag"
	"github.com/capstan-operator/capstan/internal/ui"
)

const frameworkModule = "github.com/capstan-operator/capstan"

func forward(args []string) int {
	root, err := findRoot()
	if err != nil {
		fail(err)
		return 1
	}
	binary := filepath.Join(root, "bin", "app")
	if !upToDate(root, binary) {
		if err := goBuild(root, binary); err != nil {
			return 1
		}
	}
	if err := os.Chdir(root); err != nil {
		fail(err)
		return 1
	}
	err = syscall.Exec(binary, append([]string{binary}, args...), os.Environ())
	fail(&diag.Diagnostic{
		Message: "cannot run the project",
		Cause:   err,
		Helps:   []string{"build it with `go build -o bin/app .`, then run the command again"},
	})
	return 1
}

func findRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if requiresOperator(filepath.Join(dir, "go.mod")) || workspaceUsesOperator(dir) {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", diag.NotInProject(nil)
		}
		dir = parent
	}
}

func requiresOperator(gomod string) bool {
	f, err := os.Open(gomod)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(scanner.Text()), "require"))
		line = strings.TrimSpace(strings.TrimPrefix(line, "replace"))
		fields := strings.Fields(line)
		if len(fields) > 0 && fields[0] == frameworkModule {
			return true
		}
	}
	return false
}

func goBuild(root, binary string) error {
	cmd := exec.Command("go", "build", "-o", binary, ".")
	cmd.Dir = root
	if !inWorkspace(root) {
		cmd.Env = append(os.Environ(), "GOWORK=off")
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		ui.Errorf(stdio(), "build failed:\n%s", strings.TrimRight(string(out), "\n"))
	}
	return err
}

func inWorkspace(root string) bool {
	return slices.Contains(workspaceModules(root), filepath.Clean(root))
}

func workspaceUsesOperator(dir string) bool {
	modules := workspaceModules(dir)
	if !slices.Contains(modules, filepath.Clean(dir)) {
		return false
	}
	return slices.ContainsFunc(modules, func(module string) bool {
		return modulePath(filepath.Join(module, "go.mod")) == frameworkModule
	})
}

func workspaceModules(dir string) []string {
	work := workFile(dir)
	if work == "" {
		return nil
	}
	data, err := os.ReadFile(work)
	if err != nil {
		return nil
	}
	file, err := modfile.ParseWork(work, data, nil)
	if err != nil {
		return nil
	}
	var modules []string
	for _, use := range file.Use {
		module := use.Path
		if !filepath.IsAbs(module) {
			module = filepath.Join(filepath.Dir(work), module)
		}
		modules = append(modules, filepath.Clean(module))
	}
	return modules
}

func workFile(dir string) string {
	if env := os.Getenv("GOWORK"); env != "" {
		if env == "off" {
			return ""
		}
		return env
	}
	for {
		candidate := filepath.Join(dir, "go.work")
		if _, err := os.Stat(candidate); err == nil {
			return candidate
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

func modulePath(gomod string) string {
	data, err := os.ReadFile(gomod)
	if err != nil {
		return ""
	}
	for line := range strings.Lines(string(data)) {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(line), "module "); ok {
			return strings.TrimSpace(rest)
		}
	}
	return ""
}
