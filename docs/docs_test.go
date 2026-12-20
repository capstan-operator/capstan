package docs

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

const frameworkRoot = ".."

var (
	nameRef    = regexp.MustCompile(`\b([a-z][a-z0-9]*)\.([A-Z][A-Za-z0-9_]*)(?:\.([A-Z][A-Za-z0-9_]*))?`)
	headingRe  = regexp.MustCompile("^(#{2,3}) (.+)$")
	anchorRe   = regexp.MustCompile(`^<a name="([^"]+)"></a>$`)
	tocRe      = regexp.MustCompile(`^( {4})?- \[(.+)\]\(#([^)]+)\)$`)
	linkRe     = regexp.MustCompile(`\[[^\]]*\]\(([^)\s]+)\)`)
	nonSlugRe  = regexp.MustCompile(`[^a-z0-9 -]`)
	skipPages  = map[string]bool{"STYLE.md": true}
	indexPages = map[string]bool{"documentation.md": true}
	listPages  = map[string]bool{"upgrade.md": true}

	kubernetesSchemaNames = map[string]bool{
		"GroupVersion": true, "GroupVersionKind": true, "GroupKind": true,
		"GroupResource": true, "GroupVersionResource": true,
	}
)

type pkgNames map[string]map[string]bool

func loadPackages(t *testing.T) map[string]pkgNames {
	t.Helper()
	pkgs := map[string]pkgNames{}
	err := filepath.WalkDir(frameworkRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case "internal", "docs", "testdata", "bin", "stubs", "orphanversions", "scopetest", "versiontest", "conversionguard", "fixture":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		file, perr := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
		if perr != nil {
			return nil
		}
		if pkgs[file.Name.Name] == nil {
			pkgs[file.Name.Name] = pkgNames{}
		}
		collect(pkgs[file.Name.Name], file)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return map[string]pkgNames(pkgs)
}

func add(p pkgNames, name string, members ...string) {
	if !ast.IsExported(name) {
		return
	}
	if p[name] == nil {
		p[name] = map[string]bool{}
	}
	for _, m := range members {
		if ast.IsExported(m) {
			p[name][m] = true
		}
	}
}

func collect(p pkgNames, file *ast.File) {
	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			if d.Recv == nil {
				add(p, d.Name.Name)
				continue
			}
			add(p, receiverName(d.Recv.List[0].Type), d.Name.Name)
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				switch s := spec.(type) {
				case *ast.TypeSpec:
					add(p, s.Name.Name, memberNames(s.Type)...)
				case *ast.ValueSpec:
					for _, n := range s.Names {
						add(p, n.Name)
					}
				}
			}
		}
	}
}

func receiverName(expr ast.Expr) string {
	switch e := expr.(type) {
	case *ast.StarExpr:
		return receiverName(e.X)
	case *ast.IndexExpr:
		return receiverName(e.X)
	case *ast.IndexListExpr:
		return receiverName(e.X)
	case *ast.Ident:
		return e.Name
	}
	return ""
}

func memberNames(expr ast.Expr) []string {
	var names []string
	var fields *ast.FieldList
	switch e := expr.(type) {
	case *ast.StructType:
		fields = e.Fields
	case *ast.InterfaceType:
		fields = e.Methods
	}
	if fields == nil {
		return nil
	}
	for _, f := range fields.List {
		for _, n := range f.Names {
			names = append(names, n.Name)
		}
	}
	return names
}

func pages(t *testing.T) []string {
	t.Helper()
	files, err := filepath.Glob("*.md")
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, f := range files {
		if !skipPages[f] {
			out = append(out, f)
		}
	}
	sort.Strings(out)
	return out
}

func readLines(t *testing.T, file string) []string {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(string(b), "\n")
}

func outsideFences(lines []string) map[int]bool {
	prose := map[int]bool{}
	in := false
	for i, l := range lines {
		if strings.HasPrefix(strings.TrimSpace(l), "```") {
			in = !in
			continue
		}
		if !in {
			prose[i] = true
		}
	}
	return prose
}

func slug(title string) string {
	s := strings.ToLower(strings.ReplaceAll(title, "`", ""))
	s = nonSlugRe.ReplaceAllString(s, "")
	return strings.Join(strings.Fields(s), "-")
}

func TestEveryFrameworkNameInThePagesExists(t *testing.T) {
	pkgs := loadPackages(t)
	for _, file := range pages(t) {
		for i, line := range readLines(t, file) {
			for _, m := range nameRef.FindAllStringSubmatch(line, -1) {
				checkNameRef(t, pkgs, file, i+1, m[1], m[2], m[3])
			}
		}
	}
}

func checkNameRef(t *testing.T, pkgs map[string]pkgNames, file string, line int, pkg, name, member string) {
	t.Helper()
	if pkg == "schema" && kubernetesSchemaNames[name] {
		return
	}
	names, ok := pkgs[pkg]
	if !ok {
		return
	}
	members, found := names[name]
	if !found {
		t.Errorf("%s:%d: package %s has no exported %s", file, line, pkg, name)
		return
	}
	if member != "" && len(members) > 0 && !members[member] {
		t.Errorf("%s:%d: %s.%s has no exported member %s", file, line, pkg, name, member)
	}
}

type heading struct {
	level int
	title string
	line  int
}

func headings(lines []string) []heading {
	prose := outsideFences(lines)
	var out []heading
	for i, l := range lines {
		if !prose[i] {
			continue
		}
		if m := headingRe.FindStringSubmatch(l); m != nil {
			out = append(out, heading{len(m[1]), m[2], i})
		}
	}
	return out
}

func pageList(t *testing.T) []string {
	var out []string
	for _, file := range pages(t) {
		if !indexPages[file] && !listPages[file] {
			out = append(out, file)
		}
	}
	return out
}

func TestEveryHeadingHasAnAnchorWithItsSlug(t *testing.T) {
	for _, file := range pageList(t) {
		lines := readLines(t, file)
		for _, h := range headings(lines) {
			want := fmt.Sprintf(`<a name="%s"></a>`, slug(h.title))
			if h.line == 0 || strings.TrimSpace(lines[h.line-1]) != want {
				t.Errorf("%s:%d: heading %q needs %s on the line before", file, h.line+1, h.title, want)
			}
		}
	}
}

func TestTheTopListMatchesTheHeadings(t *testing.T) {
	for _, file := range pageList(t) {
		lines := readLines(t, file)
		var want []string
		for _, h := range headings(lines) {
			indent := ""
			if h.level == 3 {
				indent = "    "
			}
			want = append(want, fmt.Sprintf("%s- [%s](#%s)", indent, h.title, slug(h.title)))
		}
		var got []string
		first := 0
		for i, l := range lines {
			if tocRe.MatchString(l) {
				if len(got) == 0 {
					first = i + 1
				}
				got = append(got, l)
			}
		}
		if strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Errorf("%s:%d: the top list does not match the H2 and H3 headings\nwant:\n%s\ngot:\n%s", file, first, strings.Join(want, "\n"), strings.Join(got, "\n"))
		}
	}
}

func anchorsOf(t *testing.T, file string) map[string]bool {
	out := map[string]bool{}
	for _, l := range readLines(t, file) {
		if m := anchorRe.FindStringSubmatch(strings.TrimSpace(l)); m != nil {
			out[m[1]] = true
		}
	}
	return out
}

func TestEveryRelativeLinkResolves(t *testing.T) {
	for _, file := range pages(t) {
		lines := readLines(t, file)
		prose := outsideFences(lines)
		for i, l := range lines {
			if !prose[i] {
				continue
			}
			for _, m := range linkRe.FindAllStringSubmatch(l, -1) {
				checkLink(t, file, i+1, m[1])
			}
		}
	}
}

func checkLink(t *testing.T, file string, line int, target string) {
	t.Helper()
	if strings.Contains(target, "://") || strings.HasPrefix(target, "mailto:") {
		return
	}
	path, anchor, _ := strings.Cut(target, "#")
	if path == "" {
		path = file
	}
	if !strings.HasSuffix(path, ".md") {
		return
	}
	if _, err := os.Stat(path); err != nil {
		t.Errorf("%s:%d: link to %s: file does not exist", file, line, path)
		return
	}
	if anchor != "" && !anchorsOf(t, path)[anchor] {
		t.Errorf("%s:%d: link to %s: no anchor %q", file, line, path, anchor)
	}
}
