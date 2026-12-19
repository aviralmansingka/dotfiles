package architecture_test

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const module = "mission.local/prototype/"

var allowed = map[string]bool{
	"cmd/mission -> internal/platform":                           true,
	"cmd/mission -> os/exec":                                     true,
	"internal/adapters/githubsync -> internal/adapters/mirror":   true,
	"internal/adapters/github -> internal/adapters/ticketmd":     true,
	"internal/adapters/httpbus -> internal/adapters/blobstore":   true,
	"internal/adapters/httpbus -> internal/platform":             true,
	"internal/adapters/linearsync -> internal/adapters/mirror":   true,
	"internal/adapters/linear -> internal/adapters/ticketmd":     true,
	"internal/adapters/pgbus -> internal/adapters/blobstore":     true,
	"internal/adapters/pgbus -> internal/platform":               true,
	"internal/adapters/sqlitebus -> internal/adapters/blobstore": true,
	"internal/adapters/sqlitebus -> internal/platform":           true,
	"internal/adapters/unfurl -> internal/adapters/slack":        true,
	"internal/adapters/checks -> internal/platform":              true,
	"internal/adapters/gitworktree -> internal/platform":         true,
	"internal/adapters/vaultfs -> internal/platform":             true,
	"internal/platform: outside every layer":                     true,
	"internal/ports/bus -> internal/platform":                    true,
	"internal/ports/bus -> os":                                   true,
	"internal/ui/holotable -> internal/platform":                 true,
}

type layer struct {
	name    string
	may     []string
	stdlib  []string
	ownTree bool
}

var layers = []struct {
	prefix string
	layer
}{
	{"internal/domain/", layer{"domain", []string{"domain"}, []string{"os", "os/exec", "net", "net/http", "database/sql"}, false}},
	{"internal/ports/", layer{"ports", []string{"domain", "ports"}, []string{"os", "os/exec", "database/sql"}, false}},
	{"internal/app/", layer{"app", []string{"domain", "ports", "app"}, []string{"os/exec", "net", "net/http", "database/sql"}, false}},
	{"internal/adapters/", layer{"adapters", []string{"domain", "ports"}, nil, true}},
	{"internal/ui/", layer{"ui", []string{"domain", "ports", "app", "ui"}, []string{"database/sql"}, false}},
	{"cmd/", layer{"cmd", []string{"domain", "ports", "app", "adapters", "ui"}, []string{"os/exec"}, false}},
}

func layerOf(pkg string) (string, layer, bool) {
	for _, l := range layers {
		if strings.HasPrefix(pkg+"/", l.prefix) {
			return l.prefix, l.layer, true
		}
	}
	return "", layer{}, false
}

func adapterRoot(pkg string) string {
	rest := strings.TrimPrefix(pkg, "internal/adapters/")
	name, _, _ := strings.Cut(rest, "/")
	return "internal/adapters/" + name
}

func imports(t *testing.T) map[string][]string {
	t.Helper()
	graph := map[string][]string{}
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != "." && (strings.HasPrefix(d.Name(), ".") || d.Name() == "testdata") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		pkg := filepath.ToSlash(filepath.Dir(path))
		graph[pkg] = append(graph[pkg], "")
		for _, spec := range f.Imports {
			p, _ := strconv.Unquote(spec.Path.Value)
			graph[pkg] = append(graph[pkg], p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return graph
}

func violations(graph map[string][]string) []string {
	var found []string
	add := func(v string) {
		if !slices.Contains(found, v) {
			found = append(found, v)
		}
	}
	for pkg, deps := range graph {
		_, from, ok := layerOf(pkg)
		if !ok {
			add(pkg + ": outside every layer")
			continue
		}
		for _, dep := range deps {
			if dep == "" {
				continue
			}
			if slices.Contains(from.stdlib, dep) {
				add(pkg + " -> " + dep)
				continue
			}
			internal, ok := strings.CutPrefix(dep, module)
			if !ok {
				continue
			}
			_, to, ok := layerOf(internal)
			switch {
			case !ok:
				add(pkg + " -> " + internal)
			case from.ownTree && to.name == from.name && adapterRoot(pkg) == adapterRoot(internal):
			case !slices.Contains(from.may, to.name):
				add(pkg + " -> " + internal)
			}
		}
	}
	slices.Sort(found)
	return found
}

func TestDependencyRules(t *testing.T) {
	if _, err := os.Stat("go.mod"); err != nil {
		t.Fatal(err)
	}
	found := violations(imports(t))
	for _, v := range found {
		if !allowed[v] {
			t.Errorf("forbidden dependency: %s", v)
		}
	}
	for v := range allowed {
		if !slices.Contains(found, v) {
			t.Errorf("allowlist entry %q no longer occurs; delete it", v)
		}
	}
}

func TestRulesCatchForbiddenEdges(t *testing.T) {
	graph := map[string][]string{
		"internal/domain/mission":     {"os", module + "internal/ports/bus"},
		"internal/ports/bus":          {module + "internal/app/missions"},
		"internal/app/missions":       {"os/exec", module + "internal/adapters/vaultfs"},
		"internal/adapters/pgbus":     {module + "internal/adapters/blobstore", module + "internal/app/missions"},
		"internal/adapters/slack/sub": {module + "internal/adapters/slack", module + "internal/ports/bus"},
		"internal/ui/holotable":       {module + "internal/adapters/sqlitebus", module + "internal/app/missions"},
		"internal/platform":           {},
		"cmd/mission":                 {"os/exec", module + "internal/adapters/vaultfs"},
	}
	want := []string{
		"cmd/mission -> os/exec",
		"internal/adapters/pgbus -> internal/adapters/blobstore",
		"internal/adapters/pgbus -> internal/app/missions",
		"internal/app/missions -> internal/adapters/vaultfs",
		"internal/app/missions -> os/exec",
		"internal/domain/mission -> internal/ports/bus",
		"internal/domain/mission -> os",
		"internal/platform: outside every layer",
		"internal/ports/bus -> internal/app/missions",
		"internal/ui/holotable -> internal/adapters/sqlitebus",
	}
	if got := violations(graph); !slices.Equal(got, want) {
		t.Fatalf("violations:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
