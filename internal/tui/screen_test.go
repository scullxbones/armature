package tui

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/scullxbones/armature/internal/materialize"
	"github.com/stretchr/testify/require"
)

type mockScreen struct{}

func (m mockScreen) Init() tea.Cmd                      { return nil }
func (m mockScreen) Update(_ tea.Msg) (Screen, tea.Cmd) { return m, nil }
func (m mockScreen) View() string                       { return "" }
func (m mockScreen) HelpBar() string                    { return "" }
func (m mockScreen) SetSize(width, height int)          {}
func (m mockScreen) SetState(state *materialize.State)  {}

func TestScreenInterface(t *testing.T) {
	t.Parallel()
	var _ Screen = (*mockScreen)(nil)
}

func TestBoardScreensHideModelTypes(t *testing.T) {
	t.Parallel()

	_, thisFile, _, ok := runtime.Caller(0)
	require.True(t, ok)
	root := filepath.Dir(thisFile)
	banned := map[string]string{
		"Model":      "New returns a Screen; the bubbletea model stays in the package",
		"WorkerInfo": "worker rows stay inside the workers screen",
		"WithFilter": "the tree filter is applied inside the dagtree screen",
	}
	var violations []string
	for _, pkg := range []string{"dagtree", "sources", "tuivalidate", "workers"} {
		pkgDir := filepath.Join(root, pkg)
		entries, err := os.ReadDir(pkgDir)
		require.NoError(t, err)
		fset := token.NewFileSet()
		for _, entry := range entries {
			name := entry.Name()
			if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
				continue
			}
			file, parseErr := parser.ParseFile(fset, filepath.Join(pkgDir, name), nil, 0)
			require.NoError(t, parseErr, "parse %s", name)
			for _, decl := range file.Decls {
				switch d := decl.(type) {
				case *ast.FuncDecl:
					if d.Name != nil && d.Name.IsExported() {
						if reason, hit := banned[d.Name.Name]; hit {
							violations = append(violations, fmt.Sprintf("%s/%s: %s (%s)", pkg, name, d.Name.Name, reason))
						}
					}
				case *ast.GenDecl:
					for _, spec := range d.Specs {
						ts, isType := spec.(*ast.TypeSpec)
						if !isType || ts.Name == nil || !ts.Name.IsExported() {
							continue
						}
						if reason, hit := banned[ts.Name.Name]; hit {
							violations = append(violations, fmt.Sprintf("%s/%s: %s (%s)", pkg, name, ts.Name.Name, reason))
						}
					}
				}
			}
		}
	}
	require.Empty(t, violations, strings.Join(violations, "\n"))
}
