package worktree

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGCEnvelopeDryRunEmpty_REQ_THINCMD(t *testing.T) {
	t.Parallel()

	rows, help, adjuncts := GCEnvelope(nil, []string{"skip"}, []string{"fail"}, nil, true)
	assert.Empty(t, rows)
	assert.NotNil(t, rows)
	assert.Equal(t, []string{
		"dry-run: no worktrees would be removed",
		gcEnvelopeHint,
	}, help)
	assert.Equal(t, map[string]any{
		"dry_run":            true,
		"would_remove":       []string(nil),
		"would_remove_count": 0,
		"ambiguous":          []string(nil),
		"ambiguous_count":    0,
	}, adjuncts)
	_, removed := adjuncts["removed"]
	assert.False(t, removed)
}

func TestGCEnvelopeApplyEmpty_REQ_THINCMD(t *testing.T) {
	t.Parallel()

	rows, help, adjuncts := GCEnvelope(nil, nil, nil, nil, false)
	assert.Empty(t, rows)
	assert.Equal(t, []string{"no worktrees removed", gcEnvelopeHint}, help)
	assert.Equal(t, map[string]any{
		"removed":         []string(nil),
		"removed_count":   0,
		"skipped":         []string(nil),
		"skipped_count":   0,
		"failed":          []string(nil),
		"failed_count":    0,
		"ambiguous":       []string(nil),
		"ambiguous_count": 0,
	}, adjuncts)
	_, dry := adjuncts["dry_run"]
	assert.False(t, dry)
}

func TestGCEnvelopeDryRunOmitsOutcomes_REQ_THINCMD(t *testing.T) {
	t.Parallel()

	rows, help, adjuncts := GCEnvelope(
		[]string{"a", "c"},
		[]string{"skip"},
		[]string{"fail"},
		[]string{"b"},
		true,
	)
	assert.Equal(t, []gcRow{
		{ID: "a", Action: "would_remove"},
		{ID: "c", Action: "would_remove"},
		{ID: "b", Action: "ambiguous"},
	}, rows)
	assert.Equal(t, []string{"dry-run: no worktrees were removed", gcEnvelopeHint}, help)
	assert.Equal(t, []string{"a", "c"}, adjuncts["would_remove"])
	assert.Equal(t, 2, adjuncts["would_remove_count"])
	assert.Equal(t, true, adjuncts["dry_run"])
	_, skipped := adjuncts["skipped"]
	_, failed := adjuncts["failed"]
	assert.False(t, skipped)
	assert.False(t, failed)
	assertJSONRows(t, rows, `[{"id":"a","action":"would_remove"},{"id":"c","action":"would_remove"},{"id":"b","action":"ambiguous"}]`)
}

func TestGCEnvelopeApplyOrdersRows_REQ_THINCMD(t *testing.T) {
	t.Parallel()

	removed := []string{"gone"}
	skipped := []string{}
	failed := []string{"dirty"}
	ambiguous := []string{"ambig"}
	rows, help, adjuncts := GCEnvelope(removed, skipped, failed, ambiguous, false)
	assert.Equal(t, []gcRow{
		{ID: "gone", Action: "removed"},
		{ID: "dirty", Action: "failed"},
		{ID: "ambig", Action: "ambiguous"},
	}, rows)
	assert.Equal(t, []string{gcEnvelopeHint}, help)
	assert.Equal(t, removed, adjuncts["removed"])
	assert.Equal(t, skipped, adjuncts["skipped"])
	assert.Equal(t, failed, adjuncts["failed"])
	assert.Equal(t, ambiguous, adjuncts["ambiguous"])
	assert.Equal(t, 1, adjuncts["removed_count"])
	assert.Equal(t, 0, adjuncts["skipped_count"])
	assert.Equal(t, 1, adjuncts["failed_count"])
	assert.Equal(t, 1, adjuncts["ambiguous_count"])
	_, dry := adjuncts["dry_run"]
	assert.False(t, dry)
	assert.NotNil(t, adjuncts["skipped"])
}

func TestGCEnvelopeApplySkippedOnly_REQ_THINCMD(t *testing.T) {
	t.Parallel()

	rows, help, adjuncts := GCEnvelope(nil, []string{"left", "right"}, nil, nil, false)
	assert.Equal(t, []gcRow{
		{ID: "left", Action: "skipped"},
		{ID: "right", Action: "skipped"},
	}, rows)
	assert.Equal(t, []string{gcEnvelopeHint}, help)
	assert.Equal(t, []string{"left", "right"}, adjuncts["skipped"])
	assert.Equal(t, 2, adjuncts["skipped_count"])
	assert.Nil(t, adjuncts["removed"])
}

func assertJSONRows(t *testing.T, rows []gcRow, want string) {
	t.Helper()
	data, err := json.Marshal(rows)
	require.NoError(t, err)
	assert.Equal(t, want, string(data))
}
