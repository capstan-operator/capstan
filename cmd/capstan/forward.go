package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

const frameworkModule = "github.com/capstan-operator/capstan"

func forward(args []string) int {
	root, err := findRoot()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	binary := filepath.Join(root, "bin", "app")
	if err := goBuild(root, binary); err != nil {
		return 1
	}
	if err := os.Chdir(root); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	err = syscall.Exec(binary, append([]string{binary}, args...), os.Environ())
	fmt.Fprintln(os.Stderr, "cannot run the project:", err)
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
			return "", fmt.Errorf("not inside an operator project")
		}
		dir = parent
	}
}

func requiresOperator(gomod string) bool {
	f, err := os.Open(gomod)
	if err != nil {
		return false
	}
	defer f.Close()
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
		fmt.Fprintf(os.Stderr, "build failed:\n%s", out)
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
	cmd := exec.Command("go", "env", "GOWORK")
	cmd.Dir = dir
	out, err := cmd.Output()
	work := strings.TrimSpace(string(out))
	if err != nil || work == "" || work == "off" {
		return nil
	}
	out, err = exec.Command("go", "work", "edit", "-json", work).Output()
	if err != nil {
		return nil
	}
	var file struct{ Use []struct{ DiskPath string } }
	if json.Unmarshal(out, &file) != nil {
		return nil
	}
	var modules []string
	for _, use := range file.Use {
		module := use.DiskPath
		if !filepath.IsAbs(module) {
			module = filepath.Join(filepath.Dir(work), module)
		}
		modules = append(modules, filepath.Clean(module))
	}
	return modules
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
