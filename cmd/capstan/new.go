package main

import (
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const sourceEnv = "OPERATOR_CLI_SOURCE"

var skipped = map[string]bool{".git": true, "bin": true, "deploy": true}

func newProject(args []string) int {
	if len(args) != 1 || strings.HasPrefix(args[0], "-") {
		fmt.Fprintln(os.Stderr, "usage: capstan new <name>")
		return 1
	}
	name := args[0]
	source, err := resolveSource()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if err := checkTarget(name); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if err := copyTree(filepath.Join(source, "operator"), name); err != nil {
		fmt.Fprintln(os.Stderr, "copy failed:", err)
		return 1
	}
	if err := addReplace(filepath.Join(name, "go.mod"), filepath.Join(source, "framework")); err != nil {
		fmt.Fprintln(os.Stderr, "go.mod update failed:", err)
		return 1
	}
	for _, step := range [][]string{{"mod", "tidy"}, {"build", "./..."}} {
		if err := goQuiet(name, step...); err != nil {
			return 1
		}
	}
	fmt.Printf("Created %s.\n\nNext steps:\n  cd %s\n  capstan make:resource Widget --group=example.com\n", name, name)
	return 0
}

func resolveSource() (string, error) {
	value := os.Getenv(sourceEnv)
	if value == "" {
		return "", fmt.Errorf("%s is not set: point it to the folder that holds framework/ and operator/", sourceEnv)
	}
	abs, err := filepath.Abs(value)
	if err != nil {
		return "", fmt.Errorf("%s is invalid: %w", sourceEnv, err)
	}
	for _, sub := range []string{"framework", "operator"} {
		if info, err := os.Stat(filepath.Join(abs, sub)); err != nil || !info.IsDir() {
			return "", fmt.Errorf("%s=%s has no %s/ folder", sourceEnv, value, sub)
		}
	}
	return abs, nil
}

func checkTarget(name string) error {
	entries, err := os.ReadDir(name)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("cannot use %s: %w", name, err)
	}
	if len(entries) > 0 {
		return fmt.Errorf("%s exists and is not empty", name)
	}
	return nil
}

func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		if d.IsDir() && skipped[d.Name()] {
			return filepath.SkipDir
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, info.Mode().Perm())
	})
}

func addReplace(gomod, framework string) error {
	f, err := os.OpenFile(gomod, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = fmt.Fprintf(f, "\nreplace %s => %s\n", frameworkModule, framework)
	return err
}

func goQuiet(dir string, args ...string) error {
	cmd := exec.Command("go", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOWORK=off")
	out, err := cmd.CombinedOutput()
	if err != nil {
		fmt.Fprintf(os.Stderr, "go %s failed:\n%s", strings.Join(args, " "), out)
	}
	return err
}
