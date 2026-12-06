package ports

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPortsImportNoIO(t *testing.T) {
	t.Parallel()
	banned := map[string]string{
		"os":       "OS I/O",
		"os/exec":  "process I/O",
		"net":      "network I/O",
		"net/http": "HTTP I/O",
		"io/fs":    "filesystem walking",
		"github.com/scullxbones/armature/internal/adapters": "concrete adapters",
	}
	assertImports(t, "ports", banned)
}

func TestDomainDoesNotImportConcreteAdapters(t *testing.T) {
	t.Parallel()
	root := moduleRoot(t)
	internal := filepath.Join(root, "internal")
	banned := map[string]string{
		"github.com/scullxbones/armature/internal/adapters": "concrete adapters belong to cmd and adapter tests",
	}
	fset := token.NewFileSet()
	var violations []string
	err := filepath.WalkDir(internal, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "adapters" || d.Name() == "testdata" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		file, parseErr := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if parseErr != nil {
			t.Fatalf("parse %s: %v", path, parseErr)
		}
		rel, relErr := filepath.Rel(root, path)
		if relErr != nil {
			rel = path
		}
		for _, spec := range file.Imports {
			pathLit := strings.Trim(spec.Path.Value, `"`)
			if reason, hit := banned[pathLit]; hit {
				violations = append(violations, rel+": "+pathLit+" ("+reason+")")
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(violations) > 0 {
		t.Fatalf("internal packages other than adapters imported concrete adapters:\n%s", strings.Join(violations, "\n"))
	}
}

func assertImports(t *testing.T, pkg string, banned map[string]string) {
	t.Helper()
	dir := filepath.Join(moduleRoot(t), "internal", pkg)
	fset := token.NewFileSet()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var violations []string
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") || strings.HasSuffix(entry.Name(), "_test.go") {
			continue
		}
		file, parseErr := parser.ParseFile(fset, filepath.Join(dir, entry.Name()), nil, parser.ImportsOnly)
		if parseErr != nil {
			t.Fatal(parseErr)
		}
		for _, spec := range file.Imports {
			pathLit := strings.Trim(spec.Path.Value, `"`)
			if reason, hit := banned[pathLit]; hit {
				violations = append(violations, entry.Name()+": "+pathLit+" ("+reason+")")
			}
		}
	}
	if len(violations) > 0 {
		t.Fatalf("ports imported an I/O package:\n%s", strings.Join(violations, "\n"))
	}
}

func moduleRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("go.mod not found")
		}
		dir = parent
	}
}
