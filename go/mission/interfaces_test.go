package architecture_test

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const maxInterfaceEntries = 5

var wideInterfaces = map[string]int{
	"internal/ports/bus.Store":         40,
	"internal/ports/bus.DispatchQueue": 10,
	"internal/app/dispatch.Bus":        54,
	"internal/app/doctor.Bus":          41,
	"internal/app/doctor.Remote":       44,
}

var interfaceRoots = []string{"internal/domain", "internal/ports", "internal/app"}

type sourceFile struct {
	dir  string
	file *ast.File
}

type interfaceDecl struct {
	dir     string
	imports map[string]string
	spec    *ast.InterfaceType
}

func parseInterfaceSources(t *testing.T) []sourceFile {
	t.Helper()
	var files []sourceFile
	for _, root := range interfaceRoots {
		err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if strings.HasPrefix(d.Name(), ".") || d.Name() == "testdata" {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
				return nil
			}
			f, err := parser.ParseFile(token.NewFileSet(), p, nil, parser.SkipObjectResolution)
			if err != nil {
				return err
			}
			files = append(files, sourceFile{filepath.ToSlash(filepath.Dir(p)), f})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return files
}

func interfaceSizes(files []sourceFile) map[string]int {
	decls := map[string]interfaceDecl{}
	for _, sf := range files {
		imports := map[string]string{}
		for _, spec := range sf.file.Imports {
			p, _ := strconv.Unquote(spec.Path.Value)
			dir, ok := strings.CutPrefix(p, module)
			if !ok {
				continue
			}
			name := path.Base(dir)
			if spec.Name != nil {
				name = spec.Name.Name
			}
			imports[name] = dir
		}
		ast.Inspect(sf.file, func(n ast.Node) bool {
			if ts, ok := n.(*ast.TypeSpec); ok {
				if it, ok := ts.Type.(*ast.InterfaceType); ok {
					decls[sf.dir+"."+ts.Name.Name] = interfaceDecl{sf.dir, imports, it}
				}
			}
			return true
		})
	}
	var entries func(key string, seen map[string]bool) map[string]bool
	entries = func(key string, seen map[string]bool) map[string]bool {
		out := map[string]bool{}
		d := decls[key]
		if seen[key] {
			return out
		}
		seen[key] = true
		for _, field := range d.spec.Methods.List {
			if len(field.Names) > 0 {
				for _, name := range field.Names {
					out[name.Name] = true
				}
				continue
			}
			embedded := ""
			switch x := field.Type.(type) {
			case *ast.Ident:
				embedded = d.dir + "." + x.Name
			case *ast.SelectorExpr:
				if pkg, ok := x.X.(*ast.Ident); ok {
					if dir, ok := d.imports[pkg.Name]; ok {
						embedded = dir + "." + x.Sel.Name
					}
				}
			}
			if _, ok := decls[embedded]; ok {
				for name := range entries(embedded, seen) {
					out[name] = true
				}
				continue
			}
			out[fmt.Sprintf("embedded@%d", field.Pos())] = true
		}
		return out
	}
	sizes := map[string]int{}
	for key := range decls {
		sizes[key] = len(entries(key, map[string]bool{}))
	}
	return sizes
}

func interfaceViolations(sizes, allow map[string]int) []string {
	var found []string
	for key, n := range sizes {
		want, listed := allow[key]
		switch {
		case listed && n <= maxInterfaceEntries:
			found = append(found, fmt.Sprintf("%s has %d entries; delete its allowlist entry", key, n))
		case listed && n != want:
			found = append(found, fmt.Sprintf("%s has %d entries; allowlist says %d", key, n, want))
		case !listed && n > maxInterfaceEntries:
			found = append(found, fmt.Sprintf("%s has %d entries; split it into roles of at most %d", key, n, maxInterfaceEntries))
		}
	}
	for key := range allow {
		if _, ok := sizes[key]; !ok {
			found = append(found, fmt.Sprintf("%s no longer exists; delete its allowlist entry", key))
		}
	}
	slices.Sort(found)
	return found
}

func TestInterfacesStayNarrow(t *testing.T) {
	for _, v := range interfaceViolations(interfaceSizes(parseInterfaceSources(t)), wideInterfaces) {
		t.Error(v)
	}
}

func TestInterfaceRuleCatchesWidePorts(t *testing.T) {
	sources := map[string]string{
		"internal/domain/mission/a.go": `package mission
type Reader interface { Read() error; List() error }
type Small interface { Reader; Update() error }
type Shrunk interface { One() }
`,
		"internal/app/missions/a.go": `package missions
import (
	"io"
	m "mission.local/prototype/internal/domain/mission"
)
type Rebuilt interface { m.Reader; Small; A(); B() }
type Small interface { io.Reader; X(); Y(); Z(); W() }
type Wide interface { A(); B(); C(); D(); E(); F() }
type Grown interface { A(); B(); C(); D(); E(); F(); G() }
type Stale interface { A(); B(); C(); D(); E(); F() }
type Exact interface { A(); B(); C(); D(); E(); F() }
type Overlap interface { m.Reader; m.Small; Read() error }
`,
	}
	var files []sourceFile
	for name, src := range sources {
		f, err := parser.ParseFile(token.NewFileSet(), name, src, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, sourceFile{path.Dir(name), f})
	}
	sizes := interfaceSizes(files)
	if got := sizes["internal/app/missions.Rebuilt"]; got != 9 {
		t.Fatalf("Rebuilt counts %d, want 9", got)
	}
	if got := sizes["internal/app/missions.Overlap"]; got != 3 {
		t.Fatalf("Overlap counts %d, want 3", got)
	}
	allow := map[string]int{
		"internal/app/missions.Grown":   6,
		"internal/app/missions.Stale":   7,
		"internal/app/missions.Exact":   6,
		"internal/domain/mission.Small": 3,
		"internal/domain/mission.Gone":  9,
	}
	want := []string{
		"internal/app/missions.Grown has 7 entries; allowlist says 6",
		"internal/app/missions.Rebuilt has 9 entries; split it into roles of at most 5",
		"internal/app/missions.Stale has 6 entries; allowlist says 7",
		"internal/app/missions.Wide has 6 entries; split it into roles of at most 5",
		"internal/domain/mission.Gone no longer exists; delete its allowlist entry",
		"internal/domain/mission.Small has 3 entries; delete its allowlist entry",
	}
	if got := interfaceViolations(sizes, allow); !slices.Equal(got, want) {
		t.Fatalf("violations:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
