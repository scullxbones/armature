// Guards fail closed: input a guard cannot fully classify is a violation or a
// hard error, never a pass. Every new guard — repoguard registry or external —
// must be enrolled (failClosedContract or failClosedExternal).
package main

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

func TestFailClosedContract(t *testing.T) {
	t.Parallel()
	for name, fixtures := range failClosedContract() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			for _, fixture := range fixtures {
				root := fixture(t)
				if err := runRegisteredGuard(name, root); err == nil {
					t.Fatalf("guard %q passed unclassifiable input; guards must fail closed", name)
				}
			}
		})
	}
}

func TestFailClosedEnrollment(t *testing.T) {
	t.Parallel()
	enrolled := failClosedContract()
	registered := map[string]bool{}
	for _, g := range guardList(nil) {
		registered[g.name] = true
		if _, ok := enrolled[g.name]; !ok {
			t.Fatalf("guard %q is not enrolled in failClosedContract; add a fixture it cannot classify and assert it fails closed", g.name)
		}
	}
	for name := range enrolled {
		if !registered[name] {
			t.Fatalf("failClosedContract names unknown guard %q; remove it or register the guard", name)
		}
	}
}

// Guards that live outside the repoguard registry. Each named test must exist
// in its file; the test itself asserts the guard fails closed.
func failClosedExternal() []struct{ name, file, test string } {
	return []struct{ name, file, test string }{
		{name: "harnesshook-commit", file: "internal/harnesshook/failclosed_contract_test.go", test: "TestFailClosedContract"},
		{name: "skill-lint", file: "scripts/test_skill_lint.py", test: "FailClosedContract"},
	}
}

func TestFailClosedExternalEnrollment(t *testing.T) {
	t.Parallel()
	root := moduleRoot(t)
	for _, g := range failClosedExternal() {
		path := filepath.Join(root, g.file)
		src, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("guard %q: %v", g.name, err)
		}
		if !externalTestPresent(t, path, src, g.test) {
			t.Fatalf("guard %q: %s does not define %s", g.name, g.file, g.test)
		}
	}
}

func externalTestPresent(t *testing.T, path string, src []byte, name string) bool {
	t.Helper()
	if filepath.Ext(path) == ".go" {
		f, err := parser.ParseFile(token.NewFileSet(), path, src, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", path, err)
		}
		for _, d := range f.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if ok && fn.Name.Name == name {
				return true
			}
		}
		return false
	}
	return regexp.MustCompile(`(?m)^class ` + regexp.QuoteMeta(name) + `\b`).Match(src)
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

func failClosedContract() map[string][]func(*testing.T) string {
	return map[string][]func(*testing.T) string{
		"source-manifest": {func(t *testing.T) string {
			return writeTree(t, map[string]string{
				"go.mod": "module fixture\n\ngo 1.22\n",
				"internal/validate/hole.go": `package validate
import "encoding/json"
type hole struct {
	Entries map[string]json.RawMessage ` + "`json:\"entries,omitempty\"`" + `
}
`,
			})
		}},
		"test-executables": {func(t *testing.T) string {
			return writeTree(t, map[string]string{
				"go.mod": "module fixture\n\ngo 1.22\n",
				"cmd/fake/uneval_test.go": `package fake
import "os"
func write() { _ = os.WriteFile(p, body, 0o644) }
func chmod(mode os.FileMode) { _ = os.Chmod(p, mode) }
`,
			})
		}},
		"git-hermetic": {func(t *testing.T) string {
			return writeTree(t, map[string]string{
				"go.mod":                "module fixture\n\ngo 1.22\n",
				"cmd/fake/init_test.go": "package fake\nfunc f() { _ = []string{\"g\" + \"it\", \"init\"} }\n",
			})
		}},
		"gochecknoglobals-probe": {func(t *testing.T) string {
			// forbidigo is named in text and under settings, and is not enabled.
			// "- gochecknoglobals" appears only in a comment.
			yml := []byte(`# - gochecknoglobals
# forbidigo
version: "2"
linters:
  default: none
  enable:
    - errcheck
  settings:
    forbidigo:
      forbid:
        - pattern: '^time\.Now$'
          msg: use injected clock parameters instead of time.Now()
`)
			if !bytes.Contains(yml, []byte("forbidigo")) {
				t.Fatal("fixture must mention forbidigo")
			}
			if err := forbidigoTimeNowEnabled(yml); err == nil {
				t.Fatal("forbidigo mentioned in text must not count as enabled")
			}
			return writeTree(t, map[string]string{
				"go.mod":        "module fixture\n\ngo 1.22\n",
				".golangci.yml": string(yml),
			})
		}},
		"golangci-in-tests": {func(t *testing.T) string {
			return writeTree(t, map[string]string{
				"go.mod": "module fixture\n\ngo 1.22\n",
				"p/exec_test.go": `package p
import "os/exec"
func TestBad(t *testing.T) { _ = exec.Command("golangci-lint", "run") }
`,
			})
		}},
		"object-id": {func(t *testing.T) string {
			return writeTree(t, map[string]string{
				"go.mod": "module fixture\n\ngo 1.22\n",
				"internal/fake/oid.go": `package fake
var pat = "^[0-9a-f]{40}$|bogus("
`,
			})
		}},
		"residual-trls": {func(t *testing.T) string {
			return writeTree(t, map[string]string{
				"go.mod":                   "module fixture\n\ngo 1.22\n",
				"internal/foo/foo_test.go": "package foo\nfunc TestX(t *testing.T) { _ = \"run trls ready\" }\n",
			})
		}},
		"git-network": {func(t *testing.T) string {
			return writeTree(t, map[string]string{
				"go.mod": "module fixture\n\ngo 1.22\n",
				"p/net.go": `package p
func bad(c *Client) { c.cmd("fetch", "origin", "main") }
`,
			})
		}},
		"rev-verify": {func(t *testing.T) string {
			return writeTree(t, map[string]string{
				"go.mod": "module fixture\n\ngo 1.22\n",
				"p/bad.go": `package p
func bad(c *Client) { c.cmd("rev-parse", "--verify", "--bogus", "HEAD^{commit}") }
`,
			})
		}},
		"err-swallow": {
			// #536: an alias of error must not look like a non-error parameter.
			func(t *testing.T) string {
				return writeTree(t, map[string]string{
					"go.mod": "module fixture\n\ngo 1.22\n",
					"p/alias.go": `package p
import "os"
type opError = error
func ignore(err opError) { _ = err }
func use(path string) { ignore(os.Remove(path)) }
`,
				})
			},
			// #538: a type error earlier in the file must not hide a later swallow.
			func(t *testing.T) string {
				return writeTree(t, map[string]string{
					"go.mod": "module fixture\n\ngo 1.22\n",
					"p/later.go": `package p
import "os"
var bad int = "early type error"
func drop() { _ = os.Remove("later") }
`,
				})
			},
			// Unknown result: the discarded call does not resolve, so go/types
			// has no result type. Fail-open treats that as "not an error".
			func(t *testing.T) string {
				return writeTree(t, map[string]string{
					"go.mod": "module fixture\n\ngo 1.22\n",
					"p/unknown.go": `package p
func drop() { _ = missing() }
`,
				})
			},
		},
	}
}

func runRegisteredGuard(name, root string) error {
	var stdout, stderr bytes.Buffer
	for _, g := range guardList(nil) {
		if g.name != name {
			continue
		}
		return g.run(root, &stdout, &stderr)
	}
	return fmt.Errorf("guard %q is not enrolled in failClosedContract; add a fixture it cannot classify and assert it fails closed", name)
}
