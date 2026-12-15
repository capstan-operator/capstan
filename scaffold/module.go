package scaffold

import (
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/mod/modfile"

	"github.com/capstan-operator/capstan/internal/diag"
)

// ModulePath reads the module path from the go.mod in root.
func ModulePath(root string) (string, error) {
	data, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		return "", diag.NotInProject(err)
	}

	path := modfile.ModulePath(data)
	if path == "" {
		return "", refuse(fmt.Sprintf("go.mod in %s has no module path", root), "add a `module` line to go.mod")
	}

	return path, nil
}
