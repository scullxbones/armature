package output

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func showFacts() map[string]IssueFacts {
	return map[string]IssueFacts{
		"a": {ID: "a", Title: "Alpha", Type: "task", Status: "open", Outcome: "HEAD-" + strings.Repeat("n", 600) + "-TAIL"},
		"b": {ID: "b", Title: "Beta", Type: "task", Status: "open"},
	}
}

func TestShowRequiresIDBeforeLoad_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	var loaded bool
	err := Show(nil, nil, "", nil, "", false, false, func() (map[string]IssueFacts, error) {
		loaded = true
		return nil, nil
	}, nil)
	require.EqualError(t, err, "issue ID is required (via --issue flag or positional argument)")
	require.False(t, loaded)

	loadErr := errors.New("load snapshot: disk")
	var spent bool
	err = Show(&bytes.Buffer{}, &bytes.Buffer{}, "", []string{"a"}, "", false, false, func() (map[string]IssueFacts, error) {
		return nil, loadErr
	}, func([]string) ([]string, error) {
		spent = true
		return nil, nil
	})
	require.ErrorIs(t, err, loadErr)
	require.False(t, spent)
}

func TestShowMissingStopsBeforeRender_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	var stdout, stderr bytes.Buffer
	err := Show(&stdout, &stderr, "missing", []string{"a"}, "", false, false, func() (map[string]IssueFacts, error) {
		return showFacts(), nil
	}, func([]string) ([]string, error) {
		t.Fatal("spend")
		return nil, nil
	})
	require.EqualError(t, err, `issue "missing" not found`)
	require.Empty(t, stdout.String())
	require.Empty(t, stderr.String())

	err = Show(&stdout, &stderr, "", []string{"a", "nope"}, "", false, false, func() (map[string]IssueFacts, error) {
		return showFacts(), nil
	}, nil)
	require.EqualError(t, err, `issue "nope" not found`)
}

func TestShowFieldOrderAndHumanSpend_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	facts := showFacts()
	var stdout bytes.Buffer
	var spendCalls int
	err := Show(&stdout, &bytes.Buffer{}, "b", []string{"a"}, "status,title", false, true, func() (map[string]IssueFacts, error) {
		return facts, nil
	}, func(ids []string) ([]string, error) {
		spendCalls++
		require.Equal(t, []string{"b", "a"}, ids)
		return []string{"spend-b", "spend-a"}, nil
	})
	require.NoError(t, err)
	require.Equal(t, "open\nBeta\nopen\nAlpha\n", stdout.String())
	require.Zero(t, spendCalls)

	stdout.Reset()
	var stderr bytes.Buffer
	err = Show(&stdout, &stderr, "", []string{"b", "a"}, "", false, false, func() (map[string]IssueFacts, error) {
		return facts, nil
	}, func(ids []string) ([]string, error) {
		require.Equal(t, []string{"b", "a"}, ids)
		return []string{"spend-b", "spend-a"}, nil
	})
	require.NoError(t, err)
	require.Empty(t, stderr.String())
	require.Contains(t, stdout.String(), "ID:        b\n")
	require.NotContains(t, stdout.String(), "---\nID:        b\n")
	bAt := strings.Index(stdout.String(), "ID:        b\n")
	sep := strings.Index(stdout.String(), "\n---\n")
	aAt := strings.Index(stdout.String(), "ID:        a\n")
	require.Less(t, bAt, sep)
	require.Less(t, sep, aAt)
	require.Contains(t, stdout.String(), "spend-b\n")
	require.Contains(t, stdout.String(), "spend-a\n")
	require.Contains(t, stdout.String(), "-TAIL")
}

func TestShowStructuredTruncatesUnlessFull_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	facts := showFacts()
	long := facts["a"].Outcome
	var spendCalls int
	spend := func([]string) ([]string, error) {
		spendCalls++
		return nil, errors.New("rates")
	}

	var truncated bytes.Buffer
	err := Show(&truncated, &bytes.Buffer{}, "", []string{"a", "b"}, "", false, true, func() (map[string]IssueFacts, error) {
		return facts, nil
	}, spend)
	require.NoError(t, err)
	require.Zero(t, spendCalls)
	require.Contains(t, truncated.String(), "HEAD-")
	require.NotContains(t, truncated.String(), "-TAIL")
	require.Contains(t, truncated.String(), `"field":"outcome"`)
	require.Contains(t, truncated.String(), "outcome truncated (512 of 610 bytes); arm show <id> --full for complete fields")
	require.Less(t, strings.Index(truncated.String(), `"id":"a"`), strings.Index(truncated.String(), `"id":"b"`))

	var full bytes.Buffer
	err = Show(&full, &bytes.Buffer{}, "a", nil, "", true, true, func() (map[string]IssueFacts, error) {
		return facts, nil
	}, spend)
	require.NoError(t, err)
	require.Zero(t, spendCalls)
	require.Contains(t, full.String(), long)
	require.NotContains(t, full.String(), `"truncated"`)
	require.Contains(t, full.String(), `arm show <id> --field <name> extracts a scalar value, never an envelope`)
}

func TestShowSpendWarningAndShortLines_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	facts := showFacts()
	var stdout, stderr bytes.Buffer
	err := Show(&stdout, &stderr, "", []string{"a"}, "", false, false, func() (map[string]IssueFacts, error) {
		return facts, nil
	}, func([]string) ([]string, error) {
		return nil, errors.New("bad rates")
	})
	require.NoError(t, err)
	require.Equal(t, "warning: spend-to-date unavailable: bad rates\n", stderr.String())
	require.Contains(t, stdout.String(), "ID:        a\n")
	require.NotContains(t, stdout.String(), "Spend")
	require.NotContains(t, stdout.String(), "---")

	stdout.Reset()
	stderr.Reset()
	err = Show(&stdout, &stderr, "", []string{"a", "b"}, "", false, false, func() (map[string]IssueFacts, error) {
		return facts, nil
	}, func([]string) ([]string, error) {
		return []string{"only-a"}, nil
	})
	require.NoError(t, err)
	require.Empty(t, stderr.String())
	require.Contains(t, stdout.String(), "only-a\n")
	require.NotContains(t, stdout.String(), "only-b")
	require.Contains(t, stdout.String(), "ID:        b\n")

	stdout.Reset()
	err = Show(&stdout, &stderr, "", []string{"b"}, "", false, false, func() (map[string]IssueFacts, error) {
		return facts, nil
	}, nil)
	require.NoError(t, err)
	require.Contains(t, stdout.String(), "ID:        b\n")
	require.NotContains(t, stdout.String(), "only-a")
}

func TestShowHumanRenderError_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	var spent bool
	err := Show(failWriter{}, &bytes.Buffer{}, "", []string{"a"}, "", false, false, func() (map[string]IssueFacts, error) {
		return showFacts(), nil
	}, func([]string) ([]string, error) {
		spent = true
		return []string{"spend-a"}, nil
	})
	require.ErrorIs(t, err, io.ErrClosedPipe)
	require.True(t, spent)
}
