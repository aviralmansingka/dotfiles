package architecture_test

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

type statusRule struct {
	root    string
	assigns bool
}

var statusRules = []statusRule{{"internal/app", true}, {"internal/domain", false}}

func statusSelector(e ast.Expr) bool {
	for {
		p, ok := e.(*ast.ParenExpr)
		if !ok {
			break
		}
		e = p.X
	}
	s, ok := e.(*ast.SelectorExpr)
	return ok && s.Sel.Name == "Status"
}

func stringLiteral(e ast.Expr) bool {
	for {
		p, ok := e.(*ast.ParenExpr)
		if !ok {
			break
		}
		e = p.X
	}
	b, ok := e.(*ast.BasicLit)
	return ok && b.Kind == token.STRING
}

func statusViolations(fset *token.FileSet, f *ast.File, assigns bool) []string {
	var found []string
	report := func(n ast.Node, what string) {
		found = append(found, fmt.Sprintf("%s: %s", fset.Position(n.Pos()), what))
	}
	ast.Inspect(f, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.AssignStmt:
			if assigns && slices.ContainsFunc(x.Lhs, statusSelector) {
				report(x, "assigns .Status; call a domain operation")
			}
		case *ast.IncDecStmt:
			if assigns && statusSelector(x.X) {
				report(x, "assigns .Status; call a domain operation")
			}
		case *ast.BinaryExpr:
			if (x.Op == token.EQL || x.Op == token.NEQ) && (statusSelector(x.X) && stringLiteral(x.Y) || stringLiteral(x.X) && statusSelector(x.Y)) {
				report(x, "compares .Status with a string literal; use a status constant")
			}
		case *ast.SwitchStmt:
			if x.Tag == nil || !statusSelector(x.Tag) {
				return true
			}
			for _, clause := range x.Body.List {
				for _, e := range clause.(*ast.CaseClause).List {
					if stringLiteral(e) {
						report(e, "switches .Status on a string literal; use a status constant")
					}
				}
			}
		}
		return true
	})
	return found
}

func TestStatusChangesStayInDomain(t *testing.T) {
	for _, rule := range statusRules {
		err := filepath.WalkDir(rule.root, func(p string, d fs.DirEntry, err error) error {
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
			fset := token.NewFileSet()
			f, err := parser.ParseFile(fset, p, nil, parser.SkipObjectResolution)
			if err != nil {
				return err
			}
			for _, v := range statusViolations(fset, f, rule.assigns) {
				t.Error(v)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestStatusRuleCatchesViolations(t *testing.T) {
	src := `package missions
func f(r Record, a *Attempt, n int) {
	r.State.Status = "running"
	a.Status, a.Updated = mission.AttemptStopped, "now"
	a.Status += "x"
	a.Status++
	if a.Status == "failed" || "passed" != (r.State.Steps[0].Status) {
	}
	switch r.State.Status {
	case mission.StatusReady, "waiting":
	case "retrying":
	}
	switch {
	case a.Status == mission.AttemptFailed:
	}
	status := a.Status
	if status == "running" || a.Status == mission.AttemptRunning || a.Verdict == "passed" {
	}
	_ = View{Status: "running"}
}
`
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "a.go", src, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	app := statusViolations(fset, f, true)
	want := []string{
		"a.go:3:2: assigns .Status; call a domain operation",
		"a.go:4:2: assigns .Status; call a domain operation",
		"a.go:5:2: assigns .Status; call a domain operation",
		"a.go:6:2: assigns .Status; call a domain operation",
		"a.go:7:5: compares .Status with a string literal; use a status constant",
		"a.go:7:29: compares .Status with a string literal; use a status constant",
		"a.go:10:28: switches .Status on a string literal; use a status constant",
		"a.go:11:7: switches .Status on a string literal; use a status constant",
	}
	if !slices.Equal(app, want) {
		t.Fatalf("app violations:\n%s\nwant:\n%s", strings.Join(app, "\n"), strings.Join(want, "\n"))
	}
	if domain := statusViolations(fset, f, false); !slices.Equal(domain, want[4:]) {
		t.Fatalf("domain violations:\n%s\nwant:\n%s", strings.Join(domain, "\n"), strings.Join(want[4:], "\n"))
	}
}
