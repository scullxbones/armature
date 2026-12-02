package output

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

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReadyHelpEmptyReasonNamesFilterAndExpired(t *testing.T) {
	t.Parallel()

	const show = "arm show <id> for outcome, scope, and acceptance"
	const claim = "arm claim --issue <id> --worktree"
	const empty = "no issues are ready to claim; blockers are unmerged or claims are active"
	const emptyExpired = "no issues are ready to claim; expired_claims lists TTL-lapsed claims that are not in the queue"
	const waves = "dispatch one wave at a time"
	const expired = "expired_claims lists TTL-lapsed claims; they are not in the ready queue"

	tests := []struct {
		name       string
		n          int
		waves      bool
		expiredN   int
		parent     string
		assignedTo string
		wantFirst  string
		wantAll    []string
	}{
		{
			name:      "unfiltered empty blames blockers",
			wantFirst: empty,
			wantAll:   []string{empty, show},
		},
		{
			name:      "parent filter names --parent",
			parent:    "STORY-01",
			wantFirst: "no issues match --parent STORY-01",
			wantAll:   []string{"no issues match --parent STORY-01", show},
		},
		{
			name:       "assigned-to filter names --assigned-to",
			assignedTo: "worker-a",
			wantFirst:  "no issues match --assigned-to worker-a",
			wantAll:    []string{"no issues match --assigned-to worker-a", show},
		},
		{
			name:       "both filters name both flags",
			parent:     "STORY-01",
			assignedTo: "worker-a",
			wantFirst:  "no issues match --parent STORY-01 and --assigned-to worker-a",
			wantAll:    []string{"no issues match --parent STORY-01 and --assigned-to worker-a", show},
		},
		{
			name:      "expired-only empty names expired_claims not blockers",
			expiredN:  1,
			wantFirst: emptyExpired,
			wantAll:   []string{emptyExpired, show, expired},
		},
		{
			name:      "parent filter plus expired names filter and keeps expired adjunct help",
			parent:    "STORY-01",
			expiredN:  1,
			wantFirst: "no issues match --parent STORY-01",
			wantAll:   []string{"no issues match --parent STORY-01", show, expired},
		},
		{
			name:      "non-empty ignores filters",
			n:         2,
			parent:    "STORY-01",
			wantFirst: claim,
			wantAll:   []string{claim, show},
		},
		{
			name:      "waves non-empty keeps wave help",
			n:         2,
			waves:     true,
			wantFirst: waves,
			wantAll:   []string{waves, show},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := readyHelp(tc.n, tc.waves, tc.expiredN, tc.parent, tc.assignedTo)
			assert.Equal(t, tc.wantFirst, got[0])
			assert.Equal(t, tc.wantAll, got)
			if tc.n == 0 && (tc.parent != "" || tc.assignedTo != "" || tc.expiredN > 0) {
				assert.NotContains(t, got[0], "blockers", "empty help must not blame blockers when a filter or expired claim is the context")
			}
		})
	}
}

func TestOutputExportSurfaceHidesReadyHelpSentences(t *testing.T) {
	t.Parallel()

	_, thisFile, _, ok := runtime.Caller(0)
	require.True(t, ok)
	pkgDir := filepath.Dir(thisFile)

	banned := map[string]string{
		"ReadyHelp":             "WriteReadyEnvelope owns help assembly",
		"ReadyShowHelp":         "the show sentence is ListShowHelp",
		"ReadyClaimHelp":        "WriteReadyEnvelope owns the claim sentence",
		"ReadyEmptyHelp":        "WriteReadyEnvelope owns the empty sentence",
		"ReadyEmptyExpiredHelp": "WriteReadyEnvelope owns the expired-empty sentence",
		"ReadyWavesHelp":        "WriteReadyEnvelope owns the wave sentence",
		"ReadyExpiredHelp":      "WriteReadyEnvelope owns the expired adjunct sentence",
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
				case *ast.ValueSpec:
					for _, ident := range ts.Names {
						if reason, hit := banned[ident.Name]; hit && ident.IsExported() {
							violations = append(violations, fmt.Sprintf("%s: %s (%s)", name, ident.Name, reason))
						}
					}
				}
			}
		}
		for _, spec := range file.Decls {
			fn, isFn := spec.(*ast.FuncDecl)
			if !isFn || fn.Recv != nil || fn.Name == nil {
				continue
			}
			if reason, hit := banned[fn.Name.Name]; hit && fn.Name.IsExported() {
				violations = append(violations, fmt.Sprintf("%s: %s (%s)", name, fn.Name.Name, reason))
			}
		}
	}
	require.Empty(t, violations, strings.Join(violations, "\n"))
}
