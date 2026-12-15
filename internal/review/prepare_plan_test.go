package review_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/scullxbones/armature/internal/gitoid"
	"github.com/scullxbones/armature/internal/review"
	"github.com/stretchr/testify/require"
)

func TestPlanPrepareOutcome_REQ_THINCMD(t *testing.T) {
	t.Parallel()

	t.Run("missing issue", func(t *testing.T) {
		t.Parallel()
		resolveCalls := 0
		_, _, _, err := review.PlanPrepare(
			preparePlanGit(t), "T-1", "main", "HEAD", "", false,
			nil, "", "", "", "",
			func() (string, string, func() string, error) {
				resolveCalls++
				return "", "", nil, nil
			},
			nil,
		)
		require.EqualError(t, err, `issue "T-1" not found`)
		require.Zero(t, resolveCalls)
	})

	t.Run("acceptance parse error skips the binding", func(t *testing.T) {
		t.Parallel()
		resolveCalls := 0
		_, _, _, err := review.PlanPrepare(
			preparePlanGit(t), "T-1", "main", "HEAD", "", false,
			&review.IssueData{Acceptance: "not-json"}, "Title", "task", "", "",
			func() (string, string, func() string, error) {
				resolveCalls++
				return "", "", nil, nil
			},
			nil,
		)
		require.Error(t, err)
		require.Contains(t, err.Error(), "failed to parse acceptance criteria:")
		require.Zero(t, resolveCalls)
	})

	t.Run("binding error", func(t *testing.T) {
		t.Parallel()
		_, _, _, err := review.PlanPrepare(
			preparePlanGit(t), "T-1", "main", "HEAD", "", false,
			preparePlanIssue(), "Title", "task", "", "",
			func() (string, string, func() string, error) {
				return "", "", nil, errors.New("gone")
			},
			nil,
		)
		require.EqualError(t, err, "resolve git dir for activity log: gone")
	})

	t.Run("prepare error", func(t *testing.T) {
		t.Parallel()
		git := preparePlanGit(t)
		git.resolveRevisionFn = func(rev string) (string, error) {
			return "", errors.New("missing")
		}
		_, _, _, err := review.PlanPrepare(
			git, "T-1", "main", "HEAD", "", false,
			preparePlanIssue(), "Title", "task", "", "",
			preparePlanUnbound, nil,
		)
		require.EqualError(t, err, "prepare review bundle: failed to resolve base revision main: missing")
	})

	t.Run("stdout and text file", func(t *testing.T) {
		t.Parallel()
		body, line, bundleID, err := review.PlanPrepare(
			preparePlanGit(t), "T-1", "main", "HEAD", "", true,
			preparePlanIssue(), "Title", "task", "done", "",
			preparePlanUnbound, nil,
		)
		require.NoError(t, err)
		require.Empty(t, line)
		require.Empty(t, bundleID)
		require.Contains(t, string(body), `"id": "T-1"`)

		body, line, bundleID, err = review.PlanPrepare(
			preparePlanGit(t), "T-1", "main", "HEAD", "bundle.json", false,
			preparePlanIssue(), "Title", "task", "done", "",
			preparePlanUnbound, nil,
		)
		require.NoError(t, err)
		require.Equal(t, "Review bundle written to bundle.json\n", line)
		require.Empty(t, bundleID)
		require.Contains(t, string(body), `"title": "Title"`)
	})

	t.Run("structured file returns the bundle id", func(t *testing.T) {
		t.Parallel()
		body, line, bundleID, err := review.PlanPrepare(
			preparePlanGit(t), "T-1", "main", "HEAD", "bundle.json", true,
			preparePlanIssue(), "Title", "task", "done", "",
			preparePlanUnbound, nil,
		)
		require.NoError(t, err)
		require.Empty(t, line)
		var decoded map[string]any
		require.NoError(t, json.Unmarshal(body, &decoded))
		require.Equal(t, decoded["bundle_id"], bundleID)
		require.NotEmpty(t, bundleID)
	})
}

func TestPlanPrepareActivityAndEvidence_REQ_THINCMD(t *testing.T) {
	t.Parallel()

	head := gitoid.PadSHA1("def456")

	t.Run("binding issue selects the log and ignores env", func(t *testing.T) {
		t.Parallel()
		dir := preparePlanLog(t, head)
		envCalls := 0
		body, _, _, err := review.PlanPrepare(
			preparePlanGit(t), "T-1", "main", "HEAD", "", false,
			preparePlanIssue(), "Title", "task", "", "",
			func() (string, string, func() string, error) {
				return dir, "T-1", func() string {
					envCalls++
					return "OTHER"
				}, nil
			},
			nil,
		)
		require.NoError(t, err)
		require.Zero(t, envCalls)
		require.Contains(t, string(body), `"activity"`)
		require.Contains(t, string(body), "armature-activity.log")
	})

	t.Run("empty binding uses the env fallback", func(t *testing.T) {
		t.Parallel()
		dir := preparePlanLog(t, head)
		body, _, _, err := review.PlanPrepare(
			preparePlanGit(t), "T-1", "main", "HEAD", "", false,
			preparePlanIssue(), "Title", "task", "", "",
			func() (string, string, func() string, error) {
				return dir, "", func() string { return "T-1" }, nil
			},
			nil,
		)
		require.NoError(t, err)
		require.Contains(t, string(body), `"activity"`)
	})

	t.Run("other binding and empty git dir skip the log", func(t *testing.T) {
		t.Parallel()
		dir := preparePlanLog(t, head)
		body, _, _, err := review.PlanPrepare(
			preparePlanGit(t), "T-1", "main", "HEAD", "", false,
			preparePlanIssue(), "Title", "task", "", "",
			func() (string, string, func() string, error) {
				return dir, "OTHER", func() string { return "T-1" }, nil
			},
			nil,
		)
		require.NoError(t, err)
		require.NotContains(t, string(body), `"activity"`)

		envCalls := 0
		body, _, _, err = review.PlanPrepare(
			preparePlanGit(t), "T-1", "main", "HEAD", "", false,
			preparePlanIssue(), "Title", "task", "", "",
			func() (string, string, func() string, error) {
				return "", "", func() string {
					envCalls++
					return "T-1"
				}, nil
			},
			nil,
		)
		require.NoError(t, err)
		require.Zero(t, envCalls)
		require.NotContains(t, string(body), `"activity"`)
	})

	t.Run("nil env fallback with an empty binding does not panic", func(t *testing.T) {
		t.Parallel()
		dir := preparePlanLog(t, head)
		body, _, _, err := review.PlanPrepare(
			preparePlanGit(t), "T-1", "main", "HEAD", "", false,
			preparePlanIssue(), "Title", "task", "", "",
			func() (string, string, func() string, error) {
				return dir, "", nil, nil
			},
			nil,
		)
		require.NoError(t, err)
		require.NotContains(t, string(body), `"activity"`)
	})

	t.Run("evidence attaches only for a delivery head", func(t *testing.T) {
		t.Parallel()
		records := []byte(`[{"profile":"full","command":["true"],"head_sha":"` + head + `","start":1,"end":2,"exit":0}]`)
		evidenceCalls := 0
		evidence := func() ([]byte, error) {
			evidenceCalls++
			return records, nil
		}
		body, _, _, err := review.PlanPrepare(
			preparePlanGit(t), "T-1", "main", "HEAD", "", false,
			preparePlanIssue(), "Title", "task", "", "/issues",
			preparePlanUnbound, evidence,
		)
		require.NoError(t, err)
		require.Equal(t, 1, evidenceCalls)
		require.Contains(t, string(body), `"gate_evidence"`)

		evidenceCalls = 0
		body, _, _, err = review.PlanPrepare(
			preparePlanGit(t), "T-1", "main", "HEAD", "", false,
			preparePlanIssue(), "Title", "task", "", "",
			preparePlanUnbound, evidence,
		)
		require.NoError(t, err)
		require.Zero(t, evidenceCalls)
		require.NotContains(t, string(body), `"gate_evidence"`)

		git := preparePlanGit(t)
		git.resolveRevisionFn = func(rev string) (string, error) {
			if rev == "main" {
				return gitoid.PadSHA1("abc123"), nil
			}
			return "", nil
		}
		evidenceCalls = 0
		body, _, _, err = review.PlanPrepare(
			git, "T-1", "main", "HEAD", "", false,
			preparePlanIssue(), "Title", "task", "", "/issues",
			preparePlanUnbound, evidence,
		)
		require.NoError(t, err)
		require.Zero(t, evidenceCalls)
		require.NotContains(t, string(body), `"gate_evidence"`)
	})

	t.Run("evidence read error", func(t *testing.T) {
		t.Parallel()
		_, _, _, err := review.PlanPrepare(
			preparePlanGit(t), "T-1", "main", "HEAD", "", false,
			preparePlanIssue(), "Title", "task", "", "/issues",
			preparePlanUnbound,
			func() ([]byte, error) {
				return nil, errors.New("read gate evidence: boom")
			},
		)
		require.EqualError(t, err, "attach gate evidence: read gate evidence: boom")
	})
}

func preparePlanIssue() *review.IssueData {
	return &review.IssueData{
		DefinitionOfDone: "dod",
		Scope:            []string{"file.go"},
		Acceptance:       `["criteria"]`,
	}
}

func preparePlanUnbound() (string, string, func() string, error) {
	return "", "", nil, nil
}

func preparePlanGit(t *testing.T) *mockGitAdapter {
	t.Helper()
	base := gitoid.PadSHA1("abc123")
	head := gitoid.PadSHA1("def456")
	return &mockGitAdapter{
		resolveRevisionFn: func(rev string) (string, error) {
			if rev == "main" {
				return base, nil
			}
			return head, nil
		},
		diffRangeFn: func(base, head string) (string, error) {
			return "diff --git a/file.go b/file.go\n", nil
		},
		diffNameOnlyRangeFn: func(base, head string) ([]string, error) {
			return []string{"file.go"}, nil
		},
	}
}

func preparePlanLog(t *testing.T, head string) string {
	t.Helper()
	dir := t.TempDir()
	line := `{"timestamp":"t","command":"make test","exit_code":0,"exit_code_known":true,"head_sha":"` + head + `","output_hash":"o"}` + "\n"
	require.NoError(t, os.WriteFile(filepath.Join(dir, "armature-activity.log"), []byte(line), 0o600))
	return dir
}
