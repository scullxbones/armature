package stats

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/scullxbones/armature/internal/attestation"
	"github.com/scullxbones/armature/internal/ops"
	"github.com/scullxbones/armature/internal/portfake"
	"github.com/scullxbones/armature/internal/review"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStatsCost_REQ_TOPTIER_S11_T2(t *testing.T) {
	t.Parallel()

	attJSON, err := json.Marshal(attestation.AssessmentAttestation{
		SchemaVersion:       review.SchemaVersion,
		BundleID:            "bundle-a",
		ContractFingerprint: "cf",
		DeliveryFingerprint: "df",
		BaseSHA:             "aa",
		HeadSHA:             "bb",
		ModelIdentity:       "claude-haiku-4-5",
		InputTokens:         1_000_000,
		OutputTokens:        1_000_000,
		Rating:              attestation.Green,
		ResultFingerprint:   "fp-haiku",
	})
	require.NoError(t, err)

	legacyAttJSON, err := json.Marshal(attestation.AssessmentAttestation{
		SchemaVersion:       review.SchemaVersion,
		BundleID:            "bundle-legacy",
		ContractFingerprint: "cf",
		DeliveryFingerprint: "df",
		BaseSHA:             "aa",
		HeadSHA:             "bb",
		Rating:              attestation.Green,
		ResultFingerprint:   "fp-legacy",
	})
	require.NoError(t, err)

	opList := []ops.Op{
		{
			Type:     ops.OpTransition,
			TargetID: "TASK-A",
			Payload: ops.Payload{
				To:           ops.StatusDone,
				Outcome:      "done with tokens",
				InputTokens:  1_000_000,
				OutputTokens: 0,
			},
		},
		{
			Type:     ops.OpAssessmentAttested,
			TargetID: "TASK-B",
			Payload:  ops.Payload{Assessment: attJSON},
		},
		{
			Type:     ops.OpTransition,
			TargetID: "TASK-C",
			Payload:  ops.Payload{To: ops.StatusDone, Outcome: "legacy without tokens"},
		},
		{
			Type:     ops.OpAssessmentAttested,
			TargetID: "TASK-C",
			Payload:  ops.Payload{Assessment: legacyAttJSON},
		},
		{
			Type:     ops.OpTransition,
			TargetID: "TASK-D",
			Payload: ops.Payload{
				To:             ops.StatusDone,
				Outcome:        "overlapping scope",
				PreferredModel: "claude-sonnet-4-5",
				InputTokens:    0,
				OutputTokens:   1_000_000,
			},
		},
	}

	anonAttJSON, err := json.Marshal(attestation.AssessmentAttestation{
		SchemaVersion:       review.SchemaVersion,
		BundleID:            "bundle-anon",
		ContractFingerprint: "cf",
		DeliveryFingerprint: "df",
		BaseSHA:             "aa",
		HeadSHA:             "bb",
		InputTokens:         1_000_000,
		OutputTokens:        0,
		Rating:              attestation.Green,
		ResultFingerprint:   "fp-anon",
	})
	require.NoError(t, err)
	opList = append(opList, ops.Op{
		Type:     ops.OpAssessmentAttested,
		TargetID: "TASK-E",
		Payload:  ops.Payload{Assessment: anonAttJSON},
	})

	usages := collectUsage(opList)
	require.Len(t, usages, 4, "zero/omitted token fields must not produce usage records")
	assert.Equal(t, "outcome", string(usages[0].Source))
	assert.Equal(t, "assessment", string(usages[1].Source))
	assert.Equal(t, "assessment", string(usages[3].Source))
	assert.Empty(t, usages[3].Model)

	issues := map[string]IssueInfo{
		"STORY-1": {ID: "STORY-1", Type: "story"},
		"STORY-2": {ID: "STORY-2", Type: "story"},
		"TASK-A":  {ID: "TASK-A", Type: "task", Parent: "STORY-1", Scope: []string{"pkg/a.go"}},
		"TASK-B":  {ID: "TASK-B", Type: "task", Parent: "STORY-1", Scope: []string{"pkg/b.go"}},
		"TASK-C":  {ID: "TASK-C", Type: "task", Parent: "STORY-1", Scope: []string{"pkg/c.go"}},
		"TASK-D":  {ID: "TASK-D", Type: "task", Parent: "STORY-2", Scope: []string{"pkg/a.go"}},
		"TASK-E":  {ID: "TASK-E", Type: "task", Parent: "STORY-1", Scope: []string{"pkg/e.go"}, PreferredModel: "claude-haiku-4-5"},
	}

	report := estimate(usages, issues, defaultRates())
	viaOps := Estimate(opList, issues, defaultRates())
	assert.Equal(t, report.Stories, viaOps.Stories)
	assert.Equal(t, report.byIssue, viaOps.byIssue)
	raw, err := json.Marshal(viaOps)
	require.NoError(t, err)
	assert.Contains(t, string(raw), `"input_usd_per_mtok"`)
	assert.NotContains(t, string(raw), "byIssue")

	require.Len(t, report.Stories, 2)
	byStory := map[string]totals{}
	for _, s := range report.Stories {
		byStory[s.ID] = s
	}
	assert.InDelta(t, 3.00+1.00+5.00+3.00, byStory["STORY-1"].USD, 1e-9)
	assert.Equal(t, 3_000_000, byStory["STORY-1"].InputTokens)
	assert.Equal(t, 1_000_000, byStory["STORY-1"].OutputTokens)
	assert.InDelta(t, 3.00, report.byIssue["TASK-E"].USD, 1e-9)
	assert.InDelta(t, 15.00, byStory["STORY-2"].USD, 1e-9)

	require.GreaterOrEqual(t, len(report.Waves), 2, "overlapping scopes must not share a wave")
	var waveWithA, waveWithD string
	for _, w := range report.Waves {
		for _, id := range w.Issues {
			if id == "TASK-A" {
				waveWithA = w.ID
			}
			if id == "TASK-D" {
				waveWithD = w.ID
			}
		}
	}
	assert.NotEmpty(t, waveWithA)
	assert.NotEmpty(t, waveWithD)
	assert.NotEqual(t, waveWithA, waveWithD, "TASK-A and TASK-D share scope pkg/a.go")

	storySpend := Rollup(report, "STORY-1", issues)
	assert.InDelta(t, byStory["STORY-1"].USD, storySpend.USD, 1e-9)
	assert.Contains(t, FormatSpend(storySpend), "$12.000000")
}

func TestLoadRateTableOverridesDefault(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "rates.json")
	body := []byte(`{"models":{"default":{"input_usd_per_mtok":10,"output_usd_per_mtok":20}}}`)
	require.NoError(t, os.WriteFile(path, body, 0o600))

	rates, err := loadRateTable(path)
	require.NoError(t, err)
	assert.Equal(t, 10.0, rates[defaultModel].InputUSDPerMTok)
	assert.Equal(t, 20.0, rates[defaultModel].OutputUSDPerMTok)
	assert.Equal(t, 1.0, rates["claude-haiku-4-5"].InputUSDPerMTok, "unmentioned models keep built-in rates")

	usd := usdFromTokens(1_000_000, 1_000_000, rateFor(rates, "", ""))
	assert.InDelta(t, 30.0, usd, 1e-9)
}

func TestResolveRatesPrefersRepoFile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, DefaultRatesFile)
	body := []byte(`{"models":{"default":{"input_usd_per_mtok":7,"output_usd_per_mtok":0}}}`)
	require.NoError(t, os.WriteFile(path, body, 0o600))

	rates, err := ResolveRates("", dir)
	require.NoError(t, err)
	assert.Equal(t, 7.0, rates[defaultModel].InputUSDPerMTok)

	defaults, err := ResolveRates("", t.TempDir())
	require.NoError(t, err)
	assert.Equal(t, defaultRates()[defaultModel], defaults[defaultModel])
}

func TestUSDFromTokensUsesPerMillion(t *testing.T) {
	t.Parallel()
	assert.InDelta(t, 3.0, usdFromTokens(1_000_000, 0, defaultRates()[defaultModel]), 1e-9)
	assert.InDelta(t, 15.0, usdFromTokens(0, 1_000_000, defaultRates()[defaultModel]), 1e-9)
	assert.InDelta(t, 0.0, usdFromTokens(0, 0, defaultRates()[defaultModel]), 1e-9)
}

func loadValidatedOps(opsDir string) ([]ops.Op, error) {
	loaded, err := ops.LoadFromDirValidated(portfake.IO(), opsDir)
	if err != nil {
		return nil, err
	}
	return ops.ExtractOps(loaded.Items), nil
}

func TestLoadOpsAndRateFallbacks(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	owned, err := ops.MarshalOp(ops.Op{
		Type:     ops.OpTransition,
		TargetID: "T1",
		WorkerID: "w",
		Payload:  ops.Payload{InputTokens: 10, OutputTokens: 5},
	})
	require.NoError(t, err)
	foreign, err := ops.MarshalOp(ops.Op{
		Type:     ops.OpTransition,
		TargetID: "T-FOREIGN",
		WorkerID: "other-worker",
		Payload:  ops.Payload{InputTokens: 999, OutputTokens: 999},
	})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "w.log"), append(append(owned, '\n'), append(foreign, '\n')...), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "skip.txt"), []byte("not a log"), 0o600))

	loaded, err := loadValidatedOps(dir)
	require.NoError(t, err)
	require.Len(t, loaded, 1, "ops whose worker_id mismatches the filename must be excluded")
	assert.Equal(t, "T1", loaded[0].TargetID)
	assert.Equal(t, 10, loaded[0].Payload.InputTokens)

	missing, err := loadValidatedOps(filepath.Join(dir, "no-such-ops"))
	require.NoError(t, err)
	assert.Empty(t, missing)

	notADir := filepath.Join(dir, "not-a-dir")
	require.NoError(t, os.WriteFile(notADir, []byte("x"), 0o600))
	_, err = loadValidatedOps(notADir)
	require.Error(t, err, "unreadable ops dir must not silently understate spend")

	_, err = loadRateTable(filepath.Join(dir, "missing.json"))
	require.Error(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "bad.json"), []byte("{"), 0o600))
	_, err = loadRateTable(filepath.Join(dir, "bad.json"))
	require.Error(t, err)

	flagPath := filepath.Join(dir, "flag.json")
	require.NoError(t, os.WriteFile(flagPath, []byte(`{"models":{"default":{"input_usd_per_mtok":1,"output_usd_per_mtok":1}}}`), 0o600))
	rates, err := ResolveRates(flagPath, "")
	require.NoError(t, err)
	assert.Equal(t, 1.0, rates[defaultModel].InputUSDPerMTok)

	assert.Equal(t, defaultRates()[defaultModel], rateFor(nil, "", ""))
	assert.Equal(t, defaultRates()["claude-haiku-4-5"], rateFor(defaultRates(), "claude-haiku-4-5", ""))

	issues := map[string]IssueInfo{
		"A": {ID: "A", Type: "task", Parent: "B"},
		"B": {ID: "B", Type: "task", Parent: "A"},
	}
	assert.NotEmpty(t, storyRoot("A", issues))
	assert.Equal(t, "missing", storyRoot("missing", issues))
	assert.False(t, under("ghost", "STORY", issues))

	usages := collectUsage([]ops.Op{{
		Type:     ops.OpAssessmentAttested,
		TargetID: "T1",
		Payload:  ops.Payload{Assessment: json.RawMessage(`{`)},
	}})
	assert.Empty(t, usages)
}

func TestLoadOps_UnreadableLogReturnsError(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	require.NoError(t, os.Symlink(filepath.Join(dir, "missing-target"), filepath.Join(dir, "broken.log")))

	_, err := loadValidatedOps(dir)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "broken.log")
}

func TestCollectUsage_DedupesIdempotentAssessments(t *testing.T) {
	t.Parallel()

	att := func(fp string, in, out int) json.RawMessage {
		t.Helper()
		body, err := json.Marshal(attestation.AssessmentAttestation{
			SchemaVersion:       review.SchemaVersion,
			BundleID:            "bundle-" + fp,
			ContractFingerprint: "cf",
			DeliveryFingerprint: "df",
			BaseSHA:             "aa",
			HeadSHA:             "bb",
			ModelIdentity:       "claude-haiku-4-5",
			InputTokens:         in,
			OutputTokens:        out,
			Rating:              attestation.Green,
			ResultFingerprint:   fp,
		})
		require.NoError(t, err)
		return body
	}

	usages := collectUsage([]ops.Op{
		{Type: ops.OpAssessmentAttested, TargetID: "TASK-A", Payload: ops.Payload{Assessment: att("fp-same", 1_000_000, 0)}},
		{Type: ops.OpAssessmentAttested, TargetID: "TASK-A", Payload: ops.Payload{Assessment: att("fp-same", 1_000_000, 0)}},
		{Type: ops.OpAssessmentAttested, TargetID: "TASK-B", Payload: ops.Payload{Assessment: att("fp-same", 1_000_000, 0)}},
		{Type: ops.OpAssessmentAttested, TargetID: "TASK-A", Payload: ops.Payload{Assessment: att("fp-other", 500_000, 0)}},
		{
			Type:     ops.OpAssessmentAttested,
			TargetID: "TASK-C",
			Payload:  ops.Payload{Assessment: att("fp-zero-first", 0, 0)},
		},
		{
			Type:     ops.OpAssessmentAttested,
			TargetID: "TASK-C",
			Payload:  ops.Payload{Assessment: att("fp-zero-first", 1_000_000, 0)},
		},
	})

	require.Len(t, usages, 3)
	assert.Equal(t, "TASK-A", usages[0].IssueID)
	assert.Equal(t, 1_000_000, usages[0].InputTokens)
	assert.Equal(t, "TASK-B", usages[1].IssueID)
	assert.Equal(t, "TASK-A", usages[2].IssueID)
	assert.Equal(t, 500_000, usages[2].InputTokens)
}
