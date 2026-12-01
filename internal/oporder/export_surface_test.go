package oporder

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

	"github.com/stretchr/testify/require"
)

func TestOporderExportSurfaceHidesSequenceKeys(t *testing.T) {
	t.Parallel()

	_, thisFile, _, ok := runtime.Caller(0)
	require.True(t, ok)
	pkgDir := filepath.Dir(thisFile)

	banned := map[string]string{
		"Seq":                  "sort keys stay on the located op; callers use LogFile",
		"ErrFromCommitMissing": "IsFromCommitMissing is the cold-replay predicate",
	}

	entries, err := os.ReadDir(pkgDir)
	require.NoError(t, err)
	fset := token.NewFileSet()
	var violations []string
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, parseErr := parser.ParseFile(fset, filepath.Join(pkgDir, name), nil, 0)
		require.NoError(t, parseErr, "parse %s", name)
		for _, spec := range file.Decls {
			gen, isGen := spec.(*ast.GenDecl)
			if !isGen {
				continue
			}
			for _, s := range gen.Specs {
				switch ts := s.(type) {
				case *ast.TypeSpec:
					if reason, hit := banned[ts.Name.Name]; hit && ts.Name.IsExported() {
						violations = append(violations, fmt.Sprintf("%s: %s (%s)", name, ts.Name.Name, reason))
					}
					st, isStruct := ts.Type.(*ast.StructType)
					if !isStruct || ts.Name.Name != "LocatedOp" {
						continue
					}
					for _, field := range st.Fields.List {
						for _, ident := range field.Names {
							if ident.Name == "Seq" && ident.IsExported() {
								violations = append(violations, fmt.Sprintf("%s: LocatedOp.Seq (sort keys stay in the package)", name))
							}
						}
					}
				case *ast.ValueSpec:
					for _, ident := range ts.Names {
						if reason, hit := banned[ident.Name]; hit && ident.IsExported() {
							violations = append(violations, fmt.Sprintf("%s: %s (%s)", name, ident.Name, reason))
						}
					}
				}
			}
		}
	}
	require.Empty(t, violations, strings.Join(violations, "\n"))
}
