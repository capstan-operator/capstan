package main

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/capstan-operator/capstan/console"
	"github.com/capstan-operator/capstan/internal/diag"
)

const sourceEnv = "OPERATOR_CLI_SOURCE"

var skipped = map[string]bool{".git": true, "bin": true, "deploy": true}

var (
	starterURL       = "https://github.com/capstan-operator/starter/archive/HEAD.tar.gz"
	frameworkVersion = "latest"
)

func newProject(args []string) int {
	if len(args) != 1 || strings.HasPrefix(args[0], "-") {
		fail(diag.Usage("expected one project name", "capstan new <name>"))
		return 1
	}
	name := args[0]
	source := ""
	if os.Getenv(sourceEnv) != "" {
		var err error
		if source, err = resolveSource(); err != nil {
			fail(err)
			return 1
		}
	}
	if err := checkTarget(name); err != nil {
		fail(err)
		return 1
	}
	if err := fillProject(name, source); err != nil {
		fail(err)
		return 1
	}
	named, err := nameOperator(name)
	if err != nil {
		fail(err)
		return 1
	}
	steps := []struct {
		label string
		args  []string
	}{
		{"Resolving modules", []string{"mod", "tidy"}},
		{"Building", []string{"build", "./..."}},
	}
	for _, step := range steps {
		stdio().Line(step.label)
		if err := goQuiet(name, step.args...); err != nil {
			return 1
		}
	}
	printNextSteps(stdio(), name, named)

	return 0
}

var (
	starterName = regexp.MustCompile(`(?m)^(\s*Name:\s*)"app",`)
	dnsLabel    = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$`)
)

func nameOperator(dir string) (bool, error) {
	name := filepath.Base(dir)
	if !dnsLabel.MatchString(name) {
		return false, nil
	}
	path := filepath.Join(dir, "bootstrap", "app.go")
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) || (err == nil && !starterName.Match(data)) {
		return false, nil
	}
	if err != nil {
		return false, err
	}

	return true, os.WriteFile(path, starterName.ReplaceAll(data, []byte(`${1}"`+name+`",`)), 0o644)
}

func fillProject(name, source string) error {
	if source != "" {
		stdio().Line("Copying starter")
		if err := copyTree(filepath.Join(source, "operator"), name); err != nil {
			return fmt.Errorf("copy failed: %w", err)
		}
		if err := addReplace(filepath.Join(name, "go.mod"), filepath.Join(source, "framework")); err != nil {
			return fmt.Errorf("go.mod update failed: %w", err)
		}

		return nil
	}
	stdio().Line("Downloading starter")
	if err := downloadStarter(starterURL, name); err != nil {
		return fmt.Errorf("download failed: %w", err)
	}
	stdio().Line("Requiring capstan " + frameworkVersion)
	if err := goQuiet(name, "get", frameworkModule+"@"+frameworkVersion); err != nil {
		return errors.New("cannot require the framework")
	}

	return nil
}

func downloadStarter(url, dst string) error {
	client := &http.Client{Timeout: 2 * time.Minute}
	resp, err := client.Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: %s", url, resp.Status)
	}

	return extractStarter(resp.Body, dst)
}

func extractStarter(r io.Reader, dst string) error {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return err
	}
	reader := tar.NewReader(gz)
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		_, rel, found := strings.Cut(path.Clean(header.Name), "/")
		if !found || !fs.ValidPath(rel) || slices.ContainsFunc(strings.Split(rel, "/"), func(p string) bool { return skipped[p] }) {
			continue
		}
		target := filepath.Join(dst, filepath.FromSlash(rel))
		switch header.Typeflag {
		case tar.TypeDir:
			err = os.MkdirAll(target, 0o755)
		case tar.TypeReg:
			err = writeStarterFile(target, reader, header.FileInfo().Mode().Perm())
		}
		if err != nil {
			return err
		}
	}
}

func writeStarterFile(target string, r io.Reader, mode fs.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, r); err != nil {
		f.Close()
		return err
	}

	return f.Close()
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
		stdio().Errorf("go %s failed:\n%s", strings.Join(args, " "), strings.TrimRight(string(out), "\n"))
	}
	return err
}

func printNextSteps(c *console.Console, name string, named bool) {
	todo := "Set Name and Group in bootstrap/app.go"
	if named {
		todo = "Set Group in bootstrap/app.go"
	}
	c.NewLine()
	c.Linef("Created %s.", name)
	c.NewLine()
	c.Line("Next steps:")
	c.Linef("  cd %s", name)
	c.Linef("  %s", todo)
	c.Line("  capstan make:resource Widget --group=example.com")
	c.Linef("  kind create cluster --name %s --config kind.yaml --kubeconfig bin/kubeconfig", filepath.Base(name))
	c.Line("  KUBECONFIG=bin/kubeconfig capstan dev")
}
