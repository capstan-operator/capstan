package main

import (
	"bytes"
	"fmt"
	"go/format"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/mod/modfile"
	"golang.org/x/mod/module"
	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/capstan-operator/capstan/internal/diag"
)

const (
	starterName   = "app"
	starterModule = "app"
	starterGroup  = "app.example.com"
)

func checkModule(path string) error {
	err := module.CheckImportPath(path)
	if err == nil {
		return nil
	}

	return &diag.Diagnostic{
		Message: fmt.Sprintf("%q is not a valid Go module path", path),
		Cause:   err,
		Helps:   []string{"pass a path such as --module=github.com/acme/" + suggestModule(path) + ", or just the project name"},
	}
}

func suggestModule(path string) string {
	if fixed := suggestName(path); fixed != "" {
		return fixed
	}

	return "operator"
}

func checkGroup(group string) error {
	if len(validation.IsDNS1123Subdomain(group)) == 0 && strings.Contains(group, ".") {
		return nil
	}

	return &diag.Diagnostic{
		Message: fmt.Sprintf("%q is not a valid API group", group),
		Notes:   []string{"a group is a lowercase DNS domain with at least one dot: lowercase letters, digits, `-` and `.`"},
		Helps:   []string{"pass a group such as --group=db.acme.io"},
	}
}

func rewriteModule(dir, path string) error {
	if path == starterModule {
		return nil
	}
	if err := rewriteGoMod(filepath.Join(dir, "go.mod"), path); err != nil {
		return err
	}

	return filepath.WalkDir(dir, func(file string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && skipped[d.Name()] {
			return filepath.SkipDir
		}
		if d.IsDir() || filepath.Ext(file) != ".go" {
			return nil
		}

		return rewriteFileImports(file, path)
	})
}

func rewriteGoMod(file, path string) error {
	data, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	mod, err := modfile.Parse(file, data, nil)
	if err != nil {
		return err
	}
	if err := mod.AddModuleStmt(path); err != nil {
		return err
	}
	out, err := mod.Format()
	if err != nil {
		return err
	}

	return os.WriteFile(file, out, 0o644)
}

func rewriteFileImports(file, path string) error {
	src, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	out, changed, err := rewriteImports(src, path)
	if err != nil {
		return fmt.Errorf("%s: %w", file, err)
	}
	if !changed {
		return nil
	}

	return os.WriteFile(file, out, 0o644)
}

func rewriteImports(src []byte, path string) ([]byte, bool, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "", src, parser.ParseComments)
	if err != nil {
		return nil, false, err
	}
	changed := false
	for _, spec := range file.Imports {
		old, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			return nil, false, err
		}
		if old != starterModule && !strings.HasPrefix(old, starterModule+"/") {
			continue
		}
		spec.Path.Value = strconv.Quote(path + strings.TrimPrefix(old, starterModule))
		changed = true
	}
	if !changed {
		return src, false, nil
	}
	var out bytes.Buffer
	if err := format.Node(&out, fset, file); err != nil {
		return nil, false, err
	}

	return out.Bytes(), true, nil
}
