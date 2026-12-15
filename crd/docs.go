package crd

import (
	"go/ast"
	"reflect"
	"slices"
	"strings"

	"golang.org/x/tools/go/packages"
	"k8s.io/apimachinery/pkg/runtime"
)

// Docs holds the doc comments of Go types, read from their source.
type Docs struct {
	types map[string]typeDocs
}

type typeDocs struct {
	doc    string
	fields map[string]string
}

// ReadDocs reads the doc comments of the packages that define objs and the types they contain.
// It looks for the source from dir. Packages it cannot find give no docs.
func ReadDocs(dir string, objs ...runtime.Object) *Docs {
	docs := &Docs{types: map[string]typeDocs{}}
	paths := packagePaths(objs)
	if len(paths) == 0 {
		return docs
	}

	cfg := &packages.Config{Dir: dir, Mode: packages.NeedName | packages.NeedFiles | packages.NeedSyntax}
	pkgs, err := packages.Load(cfg, paths...)
	if err != nil {
		return docs
	}
	for _, pkg := range pkgs {
		for _, file := range pkg.Syntax {
			docs.addFile(pkg.PkgPath, file)
		}
	}

	return docs
}

func packagePaths(objs []runtime.Object) []string {
	seen := map[string]bool{}
	for _, obj := range objs {
		collectPackages(reflect.TypeOf(obj), seen, map[reflect.Type]bool{})
	}

	paths := make([]string, 0, len(seen))
	for p := range seen {
		paths = append(paths, p)
	}
	slices.Sort(paths)

	return paths
}

func collectPackages(t reflect.Type, seen map[string]bool, visited map[reflect.Type]bool) {
	if visited[t] {
		return
	}
	visited[t] = true

	switch t.Kind() {
	case reflect.Pointer, reflect.Slice, reflect.Array, reflect.Map:
		collectPackages(t.Elem(), seen, visited)
	case reflect.Struct:
		if isSpecial(t) {
			return
		}
		if p := t.PkgPath(); p != "" && !strings.HasPrefix(p, "k8s.io/") {
			seen[p] = true
		}
		for sf := range t.Fields() {
			collectPackages(sf.Type, seen, visited)
		}
	}
}

func isSpecial(t reflect.Type) bool {
	return t == quantityType || t == intOrStringTyp || t == rawType || t == objectMetaType ||
		slices.Contains(timeTypes, t) || slices.Contains(durationTypes, t)
}

func (d *Docs) addFile(pkgPath string, file *ast.File) {
	for _, decl := range file.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok {
			continue
		}
		for _, spec := range gen.Specs {
			if ts, ok := spec.(*ast.TypeSpec); ok {
				d.types[pkgPath+"."+ts.Name.Name] = typeDocsOf(gen, ts)
			}
		}
	}
}

func typeDocsOf(gen *ast.GenDecl, ts *ast.TypeSpec) typeDocs {
	doc := ts.Doc
	if doc == nil && len(gen.Specs) == 1 {
		doc = gen.Doc
	}
	entry := typeDocs{doc: text(doc), fields: map[string]string{}}
	if st, ok := ts.Type.(*ast.StructType); ok {
		for _, f := range st.Fields.List {
			for _, name := range f.Names {
				entry.fields[name.Name] = text(f.Doc)
			}
		}
	}

	return entry
}

func text(group *ast.CommentGroup) string {
	if group == nil {
		return ""
	}

	return strings.Join(strings.Fields(group.Text()), " ")
}

func (d *Docs) of(t reflect.Type) typeDocs {
	if d == nil {
		return typeDocs{}
	}

	return d.types[t.PkgPath()+"."+t.Name()]
}

func (d *Docs) typeDoc(t reflect.Type) string { return d.of(t).doc }

func (d *Docs) fieldDoc(owner reflect.Type, sf reflect.StructField) string {
	if doc := d.of(owner).fields[sf.Name]; doc != "" {
		return doc
	}
	t := sf.Type
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct || isSpecial(t) {
		return ""
	}

	return d.typeDoc(t)
}
