package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/capstan-operator/capstan/console"
	"github.com/capstan-operator/capstan/internal/diag"
	"github.com/capstan-operator/capstan/internal/ui"
	"github.com/capstan-operator/capstan/scaffold"
)

const exitCancelled = 130

const sourceEnv = "OPERATOR_CLI_SOURCE"

var skipped = map[string]bool{".git": true, "bin": true, "deploy": true}

var (
	starterURL       = "https://github.com/capstan-operator/starter/archive/HEAD.tar.gz"
	frameworkVersion = "latest"
)

func newProject(args []string, flags newFlags, c *console.Console, interactive bool) int {
	if len(args) != 1 || strings.HasPrefix(args[0], "-") {
		fail(diag.Usage("expected one project name", "capstan new <name>"))
		return 1
	}
	name := args[0]
	if err := checkName(name); err != nil {
		fail(err)
		return 1
	}
	if err := checkOutsideProject(); err != nil {
		fail(err)
		return 1
	}
	if err := requireGo(); err != nil {
		fail(err)
		return 1
	}
	rail := ui.StartRail(c)
	defer rail.Close()
	abort := func(err error) int {
		rail.Close()
		fail(err)

		return 1
	}
	playBanner(rail, installedVersion())
	if offerUpdate(c, interactive, updateNow) {
		ui.Infof(c, "Run \"capstan new %s\" again to use the updated capstan.", name)
		return 0
	}
	source := ""
	if os.Getenv(sourceEnv) != "" {
		var err error
		if source, err = resolveSource(); err != nil {
			fail(err)
			return 1
		}
	}
	if err := checkTarget(name); err != nil {
		return abort(err)
	}
	answers, err := flags.resolve(context.Background(), c, name, interactive)
	if errors.Is(err, ui.ErrCancelled) {
		return exitCancelled
	}
	if err != nil {
		return abort(err)
	}
	if err := fillProject(c, name, source); err != nil {
		return abort(err)
	}
	plan, err := configureProject(c, name, answers)
	if err != nil {
		return abort(err)
	}
	steps := []struct {
		label string
		args  []string
	}{
		{"Resolving modules", []string{"mod", "tidy"}},
		{"Building", []string{"build", "./..."}},
	}
	for _, step := range steps {
		if err := goStep(c, step.label, name, step.args...); err != nil {
			return 1
		}
	}
	if answers.cluster {
		if err := createCluster(c, name); err != nil {
			fail(err)
			return 1
		}
	}
	printNextSteps(c, plan)

	return 0
}

func configureProject(c *console.Console, name string, a newAnswers) (nextPlan, error) {
	plan := nextPlan{name: name, group: a.group, resource: a.resource, cluster: a.cluster}
	if err := ui.Step(c, "Setting the module path", func() error { return rewriteModule(name, a.module) }); err != nil {
		return plan, err
	}
	var err error
	if plan.named, plan.grouped, err = configureOperator(name, a.group); err != nil {
		return plan, err
	}
	if a.resource == "" {
		return plan, nil
	}

	return plan, ui.Step(c, "Creating resource "+a.resource, func() error { return makeFirstResource(name, a) })
}

func makeFirstResource(dir string, a newAnswers) error {
	version, err := scaffold.ResolveVersion(dir, "")
	if err != nil {
		return err
	}
	resource, err := scaffold.NewResourceWithVersion(a.resource, a.group, version, "")
	if err != nil {
		return err
	}
	resource.Module = a.module
	_, err = resource.Generate(dir)

	return err
}

var (
	dnsLabel = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$`)

	errNoNameField  = errors.New(`no operator.Options literal with Name: "app"`)
	errNoGroupField = errors.New(`no operator.Options literal with Group: "app.example.com"`)
)

var invalidNameChars = regexp.MustCompile(`[^a-z0-9]+`)

func suggestName(name string) string {
	fixed := strings.Trim(invalidNameChars.ReplaceAllString(strings.ToLower(name), "-"), "-")
	if len(fixed) > 63 {
		fixed = strings.TrimRight(fixed[:63], "-")
	}

	return fixed
}

func checkName(name string) error {
	if dnsLabel.MatchString(name) {
		return nil
	}
	d := &diag.Diagnostic{
		Message: fmt.Sprintf("%q is not a valid project name", name),
		Notes:   []string{"the name is the folder, the kind cluster name and the default module path, so it must be a DNS label: lowercase letters, digits and `-`, 63 characters at most"},
	}
	if fixed := suggestName(name); fixed != "" {
		d.Helps = []string{"try capstan new " + fixed}
	}

	return d
}

func checkOutsideProject() error {
	root, err := findRoot()
	if err != nil {
		return nil
	}

	return &diag.Diagnostic{
		Message: "cannot create a project inside another capstan project",
		Notes:   []string{"found the project at " + root},
		Helps:   []string{"run `capstan new` from a folder outside the project"},
	}
}

func configureOperator(dir, group string) (named, grouped bool, err error) {
	path := filepath.Join(dir, "bootstrap", "app.go")
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, false, nil
	}
	if err != nil {
		return false, false, err
	}
	out := data
	if next, err := setOperatorName(out, filepath.Base(dir)); err == nil {
		out, named = next, true
	} else if !errors.Is(err, errNoNameField) {
		return false, false, err
	}
	if next, err := setOperatorGroup(out, group); err == nil {
		out, grouped = next, true
	} else if !errors.Is(err, errNoGroupField) {
		return false, false, err
	}
	if !named && !grouped {
		return false, false, nil
	}

	return named, grouped, os.WriteFile(path, out, 0o644)
}

func setOperatorName(src []byte, name string) ([]byte, error) {
	return setOptionsField(src, "Name", strconv.Quote(starterName), name, errNoNameField)
}

func setOperatorGroup(src []byte, group string) ([]byte, error) {
	return setOptionsField(src, "Group", strconv.Quote(starterGroup), group, errNoGroupField)
}

func setOptionsField(src []byte, key, from, to string, missing error) ([]byte, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "app.go", src, parser.ParseComments)
	if err != nil {
		return nil, err
	}
	found := false
	ast.Inspect(file, func(n ast.Node) bool {
		lit, ok := n.(*ast.CompositeLit)
		if !ok || !isOptionsType(lit.Type) {
			return true
		}
		for _, elt := range lit.Elts {
			field, ok := elt.(*ast.KeyValueExpr)
			if !ok {
				continue
			}
			name, ok := field.Key.(*ast.Ident)
			value, isString := field.Value.(*ast.BasicLit)
			if ok && name.Name == key && isString && value.Kind == token.STRING && value.Value == from {
				value.Value = strconv.Quote(to)
				found = true
			}
		}

		return true
	})
	if !found {
		return nil, missing
	}
	var out bytes.Buffer
	if err := format.Node(&out, fset, file); err != nil {
		return nil, err
	}

	return out.Bytes(), nil
}

func isOptionsType(expr ast.Expr) bool {
	sel, ok := expr.(*ast.SelectorExpr)

	return ok && sel.Sel.Name == "Options"
}

func fillProject(c *console.Console, name, source string) error {
	if source != "" {
		return ui.Step(c, "Copying starter", func() error {
			if err := copyTree(filepath.Join(source, "operator"), name); err != nil {
				return fmt.Errorf("copy failed: %w", err)
			}
			if err := addReplace(filepath.Join(name, "go.mod"), filepath.Join(source, "framework")); err != nil {
				return fmt.Errorf("go.mod update failed: %w", err)
			}

			return nil
		})
	}
	err := ui.Step(c, "Downloading starter", func() error {
		if err := downloadStarter(starterURL, name); err != nil {
			return fmt.Errorf("download failed: %w", err)
		}

		return nil
	})
	if err != nil {
		return err
	}
	if err := goStep(c, "Requiring capstan "+frameworkVersion, name, "get", frameworkModule+"@"+frameworkVersion); err != nil {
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
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: %s", url, resp.Status)
	}

	return extractStarter(&cappedReader{r: resp.Body, left: maxStarterSize}, dst)
}

var maxStarterSize int64 = 64 << 20

type cappedReader struct {
	r    io.Reader
	left int64
}

func (c *cappedReader) Read(p []byte) (int, error) {
	if c.left < 0 {
		return 0, errStarterTooLarge
	}
	if int64(len(p)) > c.left+1 {
		p = p[:c.left+1]
	}
	n, err := c.r.Read(p)
	c.left -= int64(n)
	if c.left < 0 {
		return n, errStarterTooLarge
	}

	return n, err
}

var errStarterTooLarge = errors.New("the starter archive is too large")

func extractStarter(r io.Reader, dst string) error {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return err
	}
	reader := tar.NewReader(&cappedReader{r: gz, left: maxStarterSize})
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if strings.Contains(header.Name, `\`) {
			return fmt.Errorf("the starter archive has an entry with a backslash in its path: %q", header.Name)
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
		_ = f.Close()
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
		return &diag.Diagnostic{
			Message: "cannot use " + name,
			Cause:   err,
			Helps:   []string{"pick another name, or fix the permissions of the folder"},
		}
	}
	if len(entries) > 0 {
		return &diag.Diagnostic{
			Message: name + " exists and is not empty",
			Helps:   []string{"pick another name, or empty the folder " + name + " first"},
		}
	}
	return nil
}

func copyTree(src, dst string) error {
	root, err := filepath.EvalSymlinks(src)
	if err != nil {
		return err
	}
	src = root
	copied := 0
	err = filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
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
		copied++

		return os.WriteFile(target, data, info.Mode().Perm())
	})
	if err != nil {
		return err
	}
	if copied == 0 {
		return fmt.Errorf("the starter at %s has no files", src)
	}

	return nil
}

func addReplace(gomod, framework string) error {
	f, err := os.OpenFile(gomod, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	_, err = fmt.Fprintf(f, "\nreplace %s => %s\n", frameworkModule, framework)
	return err
}

func goStep(c *console.Console, label, dir string, args ...string) error {
	var out []byte
	err := ui.Step(c, label, func() (err error) {
		cmd := exec.Command("go", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GOWORK=off")
		out, err = cmd.CombinedOutput()

		return err
	})
	if err != nil {
		ui.Errorf(c, "go %s failed:\n%s", strings.Join(args, " "), strings.TrimRight(string(out), "\n"))
	}

	return err
}
