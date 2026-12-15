package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/scullxbones/armature/internal/adapters"
	"github.com/scullxbones/armature/internal/attestation"
	"github.com/scullxbones/armature/internal/commitref"
	armerrors "github.com/scullxbones/armature/internal/errors"
	"github.com/scullxbones/armature/internal/harnesshook"
	"github.com/scullxbones/armature/internal/ops"
	"github.com/scullxbones/armature/internal/output"
	"github.com/scullxbones/armature/internal/review"
	"github.com/spf13/cobra"
)

type reviewBundleWriteRow struct {
	Path     string `json:"path"`
	Issue    string `json:"issue"`
	BundleID string `json:"bundle_id"`
}

type reviewAssessmentRow struct {
	Issue    string `json:"issue"`
	Status   string `json:"status"`
	BundleID string `json:"bundle_id"`
	Rating   string `json:"rating,omitempty"`
}

func writeReviewAssessmentEnvelope(cmd *cobra.Command, row reviewAssessmentRow) error {
	help := []string{"arm review commits " + row.Issue + " lists delivery commits for the issue"}
	if row.Status == "duplicate" {
		help = []string{"assessment already recorded for this bundle; no op was appended", help[0]}
	}
	return writeCommandEnvelope(cmd.OutOrStdout(), "assessments", []reviewAssessmentRow{row}, help, nil)
}

func newReviewCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "review",
		Short: "Manage conformance reviews for issues",
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmd.Help()
		},
	}

	cmd.AddCommand(newReviewPrepareCmd())
	cmd.AddCommand(newReviewRecordCmd())
	cmd.AddCommand(newReviewValidateCmd())
	cmd.AddCommand(newReviewCommitsCmd())
	cmd.AddCommand(newReviewSchemaCmd())

	return cmd
}

func newReviewSchemaCmd() *cobra.Command {
	var outputFile string

	cmd := &cobra.Command{
		Use:   "schema",
		Short: "Emit the ConformanceAssessment JSON Schema",
		Long: `Write the ConformanceAssessment JSON Schema shipped with the binary.

User repos without docs/schemas can still author assessments:
  arm review schema --output conformance-assessment.schema.json`,
		Args: func(cmd *cobra.Command, args []string) error {
			return mapReviewError(cobra.MaximumNArgs(0)(cmd, args))
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			return mapReviewError(runReviewSchema(cmd, outputFile))
		},
	}

	cmd.Flags().StringVar(&outputFile, "output", "", "output file (default: stdout)")
	return cmd
}

func runReviewSchema(cmd *cobra.Command, outputFile string) error {
	data := review.ConformanceAssessmentSchemaJSON
	if len(data) == 0 {
		return fmt.Errorf("embedded ConformanceAssessment schema is empty")
	}
	if outputFile == "" || outputFile == "-" {
		_, err := cmd.OutOrStdout().Write(data)
		return err
	}
	if err := os.WriteFile(filepath.Clean(outputFile), data, 0o600); err != nil {
		return fmt.Errorf("write schema: %w", err)
	}
	return nil
}

func newReviewPrepareCmd() *cobra.Command {
	var issueID, base, head, outputFile string

	cmd := &cobra.Command{
		Use:   "prepare",
		Short: "Prepare a review bundle for an issue",
		Long: `Prepare a review bundle for an issue by gathering issue metadata and computing the delivery diff.

The bundle is output as JSON to stdout or to a file specified by --output.`,
		Annotations: output.MarkArtifactOutput(nil, output.ArtifactMode{
			Citation:          output.CitationReviewBundleSchema,
			WhenAllFlagsUnset: []string{"output"},
		}),
		RunE: func(cmd *cobra.Command, args []string) error {
			return mapReviewError(runReviewPrepare(cmd, issueID, base, head, outputFile))
		},
	}

	cmd.Flags().StringVar(&issueID, "issue", "", "issue ID (required)")
	cmd.Flags().StringVar(&base, "base", "", "base revision (required)")
	cmd.Flags().StringVar(&head, "head", "", "head revision (required)")
	cmd.Flags().StringVar(&outputFile, "output", "", "output file (default: stdout)")

	return cmd
}

func runReviewPrepare(cmd *cobra.Command, issueID, base, head, outputFile string) error {
	if err := reviewPrepareArgs(issueID, base, head); err != nil {
		return err
	}
	issue, title, issueType, outcome, err := reviewPrepareIssue(cmd, issueID)
	if err != nil {
		return err
	}
	ctx := currentCtx(cmd)
	body, line, bundleID, err := review.PlanPrepare(
		adapters.New(ctx.RepoPath),
		issueID, base, head, outputFile,
		structuredFormat(cmd),
		issue, title, issueType, outcome, ctx.IssuesDir,
		func() (string, string, func() string, error) {
			return resolveReviewPrepareBinding(cmd)
		},
		func() ([]byte, error) {
			return readReviewGateRecords(ctx.IssuesDir)
		},
	)
	if err != nil {
		return err
	}
	return writeReviewPrepare(cmd, outputFile, issueID, line, bundleID, body)
}

func reviewPrepareArgs(issueID, base, head string) error {
	if issueID == "" {
		return fmt.Errorf("--issue is required")
	}
	if base == "" {
		return fmt.Errorf("--base is required")
	}
	if head == "" {
		return fmt.Errorf("--head is required")
	}
	return nil
}

func reviewPrepareIssue(cmd *cobra.Command, issueID string) (*review.IssueData, string, string, string, error) {
	snap, err := newSnapshotStore(currentCtx(cmd)).Load(cmd.Context())
	if err != nil {
		return nil, "", "", "", fmt.Errorf("load snapshot: %w", err)
	}
	issuePtr, ok := snap.Issues[issueID]
	if !ok || issuePtr == nil {
		return nil, "", "", "", nil
	}
	issue := *issuePtr
	return &review.IssueData{
		DefinitionOfDone: issue.DefinitionOfDone,
		Scope:            issue.Scope,
		Acceptance:       string(issue.Acceptance),
	}, issue.Title, issue.Type, issue.Outcome, nil
}

func resolveReviewPrepareBinding(cmd *cobra.Command) (string, string, func() string, error) {
	binding, err := harnesshook.ResolveBindingFromDir(invocationRepoPath(cmd))
	if err != nil {
		return "", "", nil, err
	}
	return binding.GitDir, binding.IssueID, func() string {
		return issueBindingFromGitDirOrEnvLookup(binding.GitDir, envFrom(cmd))
	}, nil
}

func readReviewGateRecords(issuesDir string) ([]byte, error) {
	evs, err := ops.ReadAllGateEvidence(armIO(), filepath.Join(issuesDir, "ops"))
	if err != nil {
		return nil, fmt.Errorf("read gate evidence: %w", err)
	}
	records, err := json.Marshal(evs)
	if err != nil {
		return nil, fmt.Errorf("read gate evidence: %w", err)
	}
	return records, nil
}

func writeReviewPrepare(cmd *cobra.Command, outputFile, issueID, line, bundleID string, body []byte) error {
	if outputFile != "" {
		if err := os.WriteFile(outputFile, body, 0o600); err != nil {
			return fmt.Errorf("write output file: %w", err)
		}
	}
	if line != "" {
		_, _ = fmt.Fprint(cmd.OutOrStdout(), line)
		return nil
	}
	if outputFile != "" {
		help := []string{
			"arm review record --issue " + issueID + " --assessment <assessment.json> --bundle " + outputFile,
		}
		row := reviewBundleWriteRow{Path: outputFile, Issue: issueID, BundleID: bundleID}
		return writeCommandEnvelope(cmd.OutOrStdout(), "bundles", []reviewBundleWriteRow{row}, help, nil)
	}
	_, _ = fmt.Fprintln(cmd.OutOrStdout(), string(body))
	return nil
}

func newReviewRecordCmd() *cobra.Command {
	var issueID, assessmentFile, bundleFile string

	cmd := &cobra.Command{
		Use:   "record",
		Short: "Record a conformance assessment for an issue",
		Long: `Record a conformance assessment for an issue by reading a ConformanceAssessment
from a JSON file and writing an assessment-attested operation.

How to produce assessment.json (required input when delivery base/tip are known —
not a legacy placeholder):

  1. arm review prepare --issue <id> --base <sha> --head <sha> --output bundle.json
  2. arm review schema --output conformance-assessment.schema.json
  3. Author ConformanceAssessment JSON per that schema (schema_version, bundle_id,
     contract/delivery fingerprints from the bundle, criterion results with citations).
  4. arm review validate --assessment assessment.json --bundle bundle.json
  5. arm review record --issue <id> --assessment assessment.json --bundle bundle.json

If the assessment is a duplicate of an existing one (same bundle ID), the command
is idempotent and returns success without writing a duplicate operation.

--bundle is required in help/how-to (same as remediation argv). When provided,
the command validates that all assessment citation coordinates reference lines
present in the delivery diff, and that the assessment contract fingerprint
matches the bundle contract fingerprint.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return mapReviewError(runReviewRecord(cmd, issueID, assessmentFile, bundleFile))
		},
	}

	cmd.Flags().StringVar(&issueID, "issue", "", "issue ID (required)")
	cmd.Flags().StringVar(&assessmentFile, "assessment", "", "assessment file path or '-' for stdin (required)")
	cmd.Flags().StringVar(&bundleFile, "bundle", "", "review bundle file path (required)")

	return cmd
}

func newReviewCommitsCmd() *cobra.Command {
	var issueID, branch string

	cmd := &cobra.Command{
		Use: "commits [issue-id]",
		Args: func(cmd *cobra.Command, args []string) error {
			return mapReviewError(cobra.MaximumNArgs(1)(cmd, args))
		},
		Short: "List delivery commits for an issue across all conventional-commit types",
		Long: `List delivery commits for an issue by scanning conventional-commit-style commit
messages that reference the issue ID in their scope (e.g., feat(ISSUE-ID): ..., fix(ISSUE-ID): ..., etc.).

This discovers commits across all commit type prefixes (feat, fix, refactor, test, docs, chore),
replacing the coordinator skill's feat-only grep pseudocode which silently dropped other types.

By default, only the currently checked-out branch (HEAD) is scanned. When run from a worktree
whose parent repo has a different branch checked out, or to inspect a task/story branch before
merge, pass --branch, e.g. --branch task/TASK-ID or --branch story/STORY-ID.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) > 0 {
				if issueID != "" && issueID != args[0] {
					return mapReviewError(fmt.Errorf("conflicting issue ID: positional argument %q and --issue %q disagree", args[0], issueID))
				}
				issueID = args[0]
			}
			return mapReviewError(runReviewCommits(cmd, issueID, branch))
		},
	}

	cmd.Flags().StringVar(&issueID, "issue", "", "issue ID (alternative to the positional argument)")
	cmd.Flags().StringVar(&branch, "branch", "HEAD", "branch to scan for commits (e.g. task/TASK-ID or a story branch)")

	return cmd
}

func runReviewCommits(cmd *cobra.Command, issueID, branch string) error {
	if issueID == "" {
		return fmt.Errorf("issue ID is required")
	}

	ctx := currentCtx(cmd)
	git := adapters.New(ctx.RepoPath)

	if !cmd.Flags().Changed("branch") {
		if resolved, err := adapters.New(invocationRepoPath(cmd)).CurrentBranch(); err == nil && resolved != "" {
			branch = resolved
		}
	}

	commits, err := listReviewCommits(git, issueID, branch)
	if err != nil {
		return fmt.Errorf("failed to list commits for issue %s: %w", issueID, err)
	}

	format, _ := cmd.Root().PersistentFlags().GetString("format")
	if isStructuredFormat(format) {
		help := []string{"arm review prepare --issue " + issueID + " --base <sha> --head <sha> builds a review bundle"}
		if len(commits) == 0 {
			help = []string{"no delivery commits found for " + issueID, help[0]}
		}
		return writeCommandEnvelope(cmd.OutOrStdout(), "commits", commits, help, nil)
	}

	if len(commits) == 0 {
		_, _ = fmt.Fprintf(cmd.OutOrStdout(), "No commits found for issue %s\n", issueID)
	} else {
		_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Found %d commit(s) for issue %s:\n\n", len(commits), issueID)
		for _, commit := range commits {
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%.7s %s (%s, %s)\n", commit.SHA, commit.Subject, commit.Author, commit.Date)
		}
	}

	return nil
}

func runReviewRecord(cmd *cobra.Command, issueID, assessmentFile, bundleFile string) error {
	if err := reviewRecordArgs(issueID, assessmentFile, bundleFile); err != nil {
		return err
	}
	assessment, bundle, err := reviewRecordDocs(cmd, assessmentFile, bundleFile)
	if err != nil {
		return err
	}
	issue, attestations, err := reviewRecordIssue(cmd, issueID)
	if err != nil {
		return err
	}
	format, _ := cmd.Root().PersistentFlags().GetString("format")
	recorded, err := review.PlanRecord(review.RecordInput{
		Assessment: &assessment,
		Bundle:     bundle,
		Issue:      issue,
		IssueID:    issueID,
	}, attestations, isStructuredFormat(format))
	if err != nil {
		return err
	}
	if recorded.Append != nil {
		if err := appendReviewAttestation(cmd, issueID, recorded); err != nil {
			return err
		}
	}
	return writeReviewRecord(cmd, issueID, recorded)
}

func reviewRecordArgs(issueID, assessmentFile, bundleFile string) error {
	if issueID == "" {
		return fmt.Errorf("--issue is required")
	}
	if assessmentFile == "" {
		return fmt.Errorf("--assessment is required")
	}
	if looksLikeJSONArg(bundleFile) {
		if _, err := os.Stat(filepath.Clean(bundleFile)); err != nil {
			return fmt.Errorf("--bundle expects a file path, not JSON content")
		}
	}
	return nil
}

func reviewRecordDocs(cmd *cobra.Command, assessmentFile, bundleFile string) (review.ConformanceAssessment, *review.ReviewBundle, error) {
	data, err := readAssessmentFile(cmd, assessmentFile)
	if err != nil {
		return review.ConformanceAssessment{}, nil, err
	}
	assessment, err := review.DecodeConformanceAssessment(data)
	if err != nil {
		return review.ConformanceAssessment{}, nil, fmt.Errorf("parse assessment JSON: %w", err)
	}
	if bundleFile == "" {
		return assessment, nil, nil
	}
	bundleData, err := os.ReadFile(filepath.Clean(bundleFile))
	if err != nil {
		return review.ConformanceAssessment{}, nil, fmt.Errorf("read bundle file: %w", err)
	}
	bundle, err := review.DecodeReviewBundle(bundleData)
	if err != nil {
		return review.ConformanceAssessment{}, nil, fmt.Errorf("parse bundle JSON: %w", err)
	}
	return assessment, &bundle, nil
}

func reviewRecordIssue(cmd *cobra.Command, issueID string) (*review.IssueData, []attestation.AssessmentAttestation, error) {
	snap, err := newSnapshotStore(currentCtx(cmd)).Load(cmd.Context())
	if err != nil {
		return nil, nil, fmt.Errorf("load snapshot: %w", err)
	}
	issuePtr, ok := snap.Issues[issueID]
	if !ok || issuePtr == nil {
		return nil, nil, nil
	}
	issue := *issuePtr
	return &review.IssueData{
		DefinitionOfDone: issue.DefinitionOfDone,
		Scope:            issue.Scope,
		Acceptance:       string(issue.Acceptance),
	}, issue.AssessmentAttestations, nil
}

func appendReviewAttestation(cmd *cobra.Command, issueID string, recorded review.Recorded) error {
	attJSON, err := json.Marshal(recorded.Append)
	if err != nil {
		return fmt.Errorf("marshal attestation: %w", err)
	}
	workerID, logPath, err := resolveWorkerAndLogCmd(cmd)
	if err != nil {
		return err
	}
	op := ops.Op{
		Type:      ops.OpAssessmentAttested,
		TargetID:  issueID,
		Timestamp: nowEpoch(),
		WorkerID:  workerID,
		Payload: ops.Payload{
			Assessment: json.RawMessage(attJSON),
		},
	}
	return appendLowStakesOp(mustState(cmd), logPath, op)
}

func writeReviewRecord(cmd *cobra.Command, issueID string, recorded review.Recorded) error {
	if recorded.Line != "" {
		_, _ = fmt.Fprint(cmd.OutOrStdout(), recorded.Line)
		return nil
	}
	return writeReviewAssessmentEnvelope(cmd, reviewAssessmentRow{
		Issue:    issueID,
		Status:   recorded.Status,
		BundleID: recorded.BundleID,
		Rating:   recorded.Rating,
	})
}

const codeReview1 = "TRACEABILITY-1"

func init() {
	armerrors.Register(codeReview1)
}

func looksLikeJSONArg(value string) bool {
	trimmed := strings.TrimSpace(value)
	return strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[")
}

func readAssessmentFile(cmd *cobra.Command, path string) ([]byte, error) {
	var data []byte
	var err error
	if path == "-" {
		data, err = io.ReadAll(cmd.InOrStdin())
	} else {
		data, err = os.ReadFile(filepath.Clean(path))
	}
	if err != nil {
		return nil, fmt.Errorf("read assessment file: %w", err)
	}
	return data, nil
}

func mapReviewError(err error) error {
	if mapped, done := mappedCommandFailure(err); done {
		return mapped
	}
	var skip protocolExitError
	if errors.As(err, &skip) {
		return err
	}
	msg := err.Error()
	switch {
	case strings.Contains(msg, "--issue is required"),
		strings.Contains(msg, "--base is required"),
		strings.Contains(msg, "--head is required"),
		strings.Contains(msg, "--assessment is required"),
		strings.Contains(msg, "--bundle is required"),
		strings.Contains(msg, "issue ID is required"),
		strings.Contains(msg, "conflicting issue ID"),
		strings.Contains(msg, "accepts at most"):
		return armerrors.Wrap(armerrors.CodeUSAGE, msg, []string{"arm review --help"}, err)
	case strings.Contains(msg, "read assessment file"),
		strings.Contains(msg, "parse assessment JSON"),
		strings.Contains(msg, "assessment validation failed"),
		strings.Contains(msg, "assessment coverage validation errors"):
		return armerrors.Wrap(codeReview1, msg, []string{
			"jq empty <assessment.json>",
			"arm review record --assessment <assessment.json>",
		}, err)
	case strings.Contains(msg, "failed to list commits"):
		return armerrors.Wrap(codeReview1, msg, []string{
			"arm review commits --issue <issue-id> --branch <reachable-branch>",
		}, err)
	case strings.Contains(msg, "failed to resolve base revision"),
		strings.Contains(msg, "failed to resolve head revision"):
		return armerrors.Wrap(codeReview1, msg, []string{
			"arm review prepare --issue <issue-id> --base <reachable-ref> --head <reachable-ref>",
		}, err)
	case strings.Contains(msg, "not JSON content"),
		strings.Contains(msg, "read bundle file"):
		return armerrors.Wrap(codeReview1, msg, []string{
			"arm review prepare --output <bundle.json>",
			"arm review record --bundle <bundle.json>",
		}, err)
	case strings.Contains(msg, "issue") && strings.Contains(msg, "not found"):
		return armerrors.Wrap(codeReview1, msg, []string{"arm list", "arm show"}, err)
	case strings.Contains(msg, "load snapshot"):
		return armerrors.Wrap(codeReview1, msg, []string{"arm doctor"}, err)
	default:
		return armerrors.Wrap(codeReview1, msg, []string{"arm review prepare --output <bundle.json>"}, err)
	}
}

func listReviewCommits(git *adapters.Client, issueID, branch string) ([]adapters.LogEntry, error) {
	if branch == "" {
		branch = "HEAD"
	}
	entries, err := git.LogBranch(branch, 0)
	if err != nil {
		return nil, fmt.Errorf("failed to list commits: %w", err)
	}
	results := []adapters.LogEntry{}
	for _, entry := range entries {
		if commitref.IsValidReference(entry.Subject, entry.ParentCount(), issueID) {
			results = append(results, entry)
		}
	}
	return results, nil
}
