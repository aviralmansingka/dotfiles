package architecture_test

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const (
	maxTypeMethods  = 15
	maxPackageLines = 1500
)

var wideTypes = map[string]int{}

var longPackages = map[string]int{}

type appSource struct {
	dir   string
	lines int
	file  *ast.File
}

func parseAppSource(name string, src []byte) (appSource, error) {
	f, err := parser.ParseFile(token.NewFileSet(), name, src, parser.SkipObjectResolution)
	if err != nil {
		return appSource{}, err
	}
	return appSource{path.Dir(filepath.ToSlash(name)), bytes.Count(src, []byte("\n")), f}, nil
}

func parseAppSources(t *testing.T) []appSource {
	t.Helper()
	var sources []appSource
	err := filepath.WalkDir("internal/app", func(p string, d fs.DirEntry, err error) error {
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
		src, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		s, err := parseAppSource(p, src)
		if err != nil {
			return err
		}
		sources = append(sources, s)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return sources
}

func receiverType(fn *ast.FuncDecl) string {
	e := fn.Recv.List[0].Type
	for {
		switch x := e.(type) {
		case *ast.StarExpr:
			e = x.X
		case *ast.IndexExpr:
			e = x.X
		case *ast.IndexListExpr:
			e = x.X
		case *ast.ParenExpr:
			e = x.X
		case *ast.Ident:
			return x.Name
		default:
			return ""
		}
	}
}

func appSizes(sources []appSource) (methods, lines map[string]int) {
	methods, lines = map[string]int{}, map[string]int{}
	for _, s := range sources {
		lines[s.dir] += s.lines
		for _, decl := range s.file.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv != nil && len(fn.Recv.List) > 0 {
				methods[s.dir+"."+receiverType(fn)]++
			}
		}
	}
	return methods, lines
}

func sizeViolations(kind, unit string, sizes, allow map[string]int, limit int) []string {
	var found []string
	for key, n := range sizes {
		want, listed := allow[key]
		switch {
		case listed && n <= limit:
			found = append(found, fmt.Sprintf("%s has %d %s; delete its allowlist entry", key, n, kind))
		case listed && n != want:
			found = append(found, fmt.Sprintf("%s has %d %s; allowlist says %d", key, n, kind, want))
		case !listed && n > limit:
			found = append(found, fmt.Sprintf("%s has %d %s; split it into %s of at most %d", key, n, kind, unit, limit))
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

func TestAppTypesAndPackagesStaySmall(t *testing.T) {
	methods, lines := appSizes(parseAppSources(t))
	for _, v := range sizeViolations("methods", "types", methods, wideTypes, maxTypeMethods) {
		t.Error(v)
	}
	for _, v := range sizeViolations("lines", "packages", lines, longPackages, maxPackageLines) {
		t.Error(v)
	}
}

func TestSizeRuleCatchesWideTypesAndLongPackages(t *testing.T) {
	methodsOf := func(recv string, n int) string {
		var b strings.Builder
		for i := range n {
			fmt.Fprintf(&b, "func (%s) M%d() {}\n", recv, i)
		}
		return b.String()
	}
	sources := map[string]string{
		"internal/app/runs/a.go":   "package runs\ntype Runs struct{}\ntype Small struct{}\n" + methodsOf("s *Runs", 10) + methodsOf("s Small", 15),
		"internal/app/runs/b.go":   "package runs\n" + methodsOf("s Runs", 6),
		"internal/app/ledger/a.go": "package ledger\ntype Ledger[T any] struct{}\n" + methodsOf("s *Ledger[T]", 16) + strings.Repeat("\n", 1500),
		"internal/app/views/a.go":  "package views\ntype Views struct{}\n" + methodsOf("s *Views", 17) + strings.Repeat("\n", 1480),
		"internal/app/define/a.go": "package define\ntype Definer struct{}\n" + methodsOf("s *Definer", 3),
	}
	var parsed []appSource
	for name, src := range sources {
		s, err := parseAppSource(name, []byte(src))
		if err != nil {
			t.Fatal(err)
		}
		parsed = append(parsed, s)
	}
	methods, lines := appSizes(parsed)
	if got := methods["internal/app/runs.Runs"]; got != 16 {
		t.Fatalf("Runs counts %d methods across files, want 16", got)
	}
	if got := lines["internal/app/runs"]; got != 35 {
		t.Fatalf("runs counts %d lines, want 35", got)
	}
	gotMethods := sizeViolations("methods", "types", methods, map[string]int{
		"internal/app/views.Views":    16,
		"internal/app/define.Definer": 3,
		"internal/app/runs.Gone":      20,
		"internal/app/ledger.Ledger":  16,
		"internal/app/runs.Small":     15,
	}, maxTypeMethods)
	wantMethods := []string{
		"internal/app/define.Definer has 3 methods; delete its allowlist entry",
		"internal/app/runs.Gone no longer exists; delete its allowlist entry",
		"internal/app/runs.Runs has 16 methods; split it into types of at most 15",
		"internal/app/runs.Small has 15 methods; delete its allowlist entry",
		"internal/app/views.Views has 17 methods; allowlist says 16",
	}
	if !slices.Equal(gotMethods, wantMethods) {
		t.Fatalf("method violations:\n%s\nwant:\n%s", strings.Join(gotMethods, "\n"), strings.Join(wantMethods, "\n"))
	}
	gotLines := sizeViolations("lines", "packages", lines, map[string]int{"internal/app/views": 1499}, maxPackageLines)
	wantLines := []string{
		"internal/app/ledger has 1518 lines; split it into packages of at most 1500",
		"internal/app/views has 1499 lines; delete its allowlist entry",
	}
	if !slices.Equal(gotLines, wantLines) {
		t.Fatalf("line violations:\n%s\nwant:\n%s", strings.Join(gotLines, "\n"), strings.Join(wantLines, "\n"))
	}
}
