package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/scullxbones/armature/internal/config"
	"github.com/scullxbones/armature/internal/doctor"
	armerrors "github.com/scullxbones/armature/internal/errors"
	"github.com/scullxbones/armature/internal/ops"
	"github.com/scullxbones/armature/internal/promotion"
	"github.com/spf13/cobra"
)

func newDoctorCmd() *cobra.Command {
	var strict bool
	var verbose bool
	var fix bool
	var dryRun bool
	var explain bool

	cmd := &cobra.Command{
		Use:               "doctor",
		Short:             "Run repo health checks (D1-D15); --fix reconciles expired claims",
		PersistentPreRunE: doctorPreRun,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runDoctor(cmd, strict, verbose, fix, dryRun, explain)
		},
	}

	cmd.Flags().BoolVar(&strict, "strict", false, "promote warnings to errors")
	cmd.Flags().BoolVar(&verbose, "verbose", false, "emit file path and line context for D3 violations; name uncited issue IDs for D6")
	cmd.Flags().BoolVar(&explain, "explain", false, "guided narrative and suggested remediation for non-OK checks")
	cmd.Flags().BoolVar(&fix, "fix", false, "reconcile expired claims (claimed->open, in-progress->blocked) by appending ops")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "with --fix, list planned fixes without writing any ops")
	cmd.AddCommand(newDoctorQuarantineCmd())
	return cmd
}

func doctorPreRun(cmd *cobra.Command, args []string) error {
	rootErr := cmd.Root().PersistentPreRunE(cmd, args)
	resolved, unmigrated, legacyDir, abs, legacyOps, pathErr := doctorPreRunFacts(cmd, rootErr)
	if pathErr != nil {
		return pathErr
	}
	mode, ctx, stderr := doctor.PreRun(rootErr == nil, resolved, unmigrated, legacyDir, abs, legacyOps)
	return applyDoctorPreRun(cmd, mode, ctx, stderr, rootErr)
}

func doctorPreRunFacts(cmd *cobra.Command, rootErr error) (resolved *config.Context, unmigrated, legacyDir bool, abs, legacyOps string, pathErr error) {
	if rootErr == nil {
		return nil, false, false, "", "", nil
	}
	repoPath, _ := cmd.Root().PersistentFlags().GetString("repo")
	if repoPath == "" {
		repoPath = "."
	}
	abs, pathErr = filepath.Abs(repoPath)
	if pathErr != nil {
		return nil, false, false, "", "", pathErr
	}
	if layout, layoutErr := config.ResolveLayout(armIO(), abs); layoutErr == nil {
		resolved = layout
		if layout.WorktreePath != "" {
			unmigrated = config.DetectUnmigratedLayout(layout.WorktreePath, layout.IssuesDir)
		}
	}
	legacyOps = filepath.Join(abs, ".armature", "ops")
	info, statErr := os.Stat(legacyOps)
	legacyDir = statErr == nil && info.IsDir()
	return resolved, unmigrated, legacyDir, abs, legacyOps, nil
}

func applyDoctorPreRun(cmd *cobra.Command, mode string, ctx *config.Context, stderr string, rootErr error) error {
	switch mode {
	case "ok":
		return nil
	case "layout":
		attachExecutionState(cmd, ctx)
		return nil
	case "legacy":
		state := &executionState{ctx: ctx, tracker: initPushDeps(ctx)}
		baseCtx := cmd.Context()
		if baseCtx == nil {
			baseCtx = context.Background()
		}
		cmd.SetContext(context.WithValue(baseCtx, executionStateKey{}, state))
		_, _ = fmt.Fprint(cmd.ErrOrStderr(), stderr)
		return nil
	default:
		return rootErr
	}
}

func runDoctor(cmd *cobra.Command, strict, verbose, fix, dryRun, explain bool) error {
	appCtx := currentCtx(cmd)
	format, _ := cmd.Root().PersistentFlags().GetString("format")
	session := &doctorFixSession{cmd: cmd}
	text, rows, help, exit, skip, err := doctor.Command(
		fix, dryRun, strict, verbose, explain, isStructuredFormat(format),
		time.Now(),
		appCtx.IssuesDir, appCtx.StateDir, appCtx.RepoPath, appCtx.WorktreePath,
		armIO(),
		doctorTree(cmd, appCtx, explain),
		session.worker,
		session.publish,
		session.appendOp,
	)
	if err != nil {
		if fix {
			return err
		}
		return mapDoctorLoadError(err)
	}
	if rows != nil {
		if werr := writeCommandEnvelope(cmd.OutOrStdout(), "checks", rows, help, nil); werr != nil {
			return werr
		}
	} else if text != "" {
		_, _ = fmt.Fprint(cmd.OutOrStdout(), text)
	}
	if skip {
		return skipCommandFailure(exit)
	}
	return exit
}

type doctorFixSession struct {
	cmd     *cobra.Command
	id      string
	logPath string
	err     error
	ready   bool
}

func (s *doctorFixSession) resolve() {
	if s.ready {
		return
	}
	s.id, s.logPath, s.err = resolveWorkerAndLogCmd(s.cmd)
	s.ready = true
}

func (s *doctorFixSession) worker() (string, error) {
	s.resolve()
	return s.id, s.err
}

func (s *doctorFixSession) publish() error {
	return publishLocalArmatureTipAfter(mustState(s.cmd), skipAfterIntegrate())
}

func (s *doctorFixSession) appendOp(op ops.Op) error {
	s.resolve()
	return appendHighStakesOp(mustState(s.cmd), s.logPath, op, skipAfterIntegrate())
}

func doctorTree(cmd *cobra.Command, appCtx *config.Context, explain bool) func() ([]string, func(string, []string) (string, []string), error) {
	return func() ([]string, func(string, []string) (string, []string), error) {
		store := newSnapshotStore(appCtx)
		index, err := store.ReadIndex()
		if err != nil {
			return nil, nil, err
		}
		graph, err := newPromotionGraphCache(store, index).Graph()
		if err != nil {
			return nil, nil, err
		}
		var guide func(string, []string) (string, []string)
		if explain {
			viewer := ""
			if wid, _, werr := resolveWorkerAndLogCmd(cmd); werr == nil {
				viewer = wid
			}
			opts := planOptsForRemediation(appCtx, viewer)
			g := graph
			guide = func(check string, items []string) (string, []string) {
				return doctorCheckGuidanceFor(doctor.Finding{Check: check, Items: items}, g, opts)
			}
		}
		return promotion.TreeConsistencyViolations(graph), guide, nil
	}
}

func newDoctorQuarantineCmd() *cobra.Command {
	var logName string
	var line int
	cmd := &cobra.Command{
		Use:    "quarantine",
		Short:  "Move a corrupt ops log line into a sidecar without deleting it",
		Hidden: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			appCtx := currentCtx(cmd)
			opsDir := filepath.Join(appCtx.IssuesDir, "ops")
			base := filepath.Base(logName)
			if base == "." || base == string(filepath.Separator) || !strings.HasSuffix(base, ".log") {
				return armerrors.Wrap("DOCTOR-1", "quarantine --log must be an ops *.log basename", []string{"arm doctor"}, nil)
			}
			logPath := filepath.Join(opsDir, base)
			if err := ops.QuarantineLogLine(armIO(), logPath, line, time.Now().Unix()); err != nil {
				return mapDoctorLoadError(err)
			}
			if gc := worktreeGit(appCtx); gc != nil && appCtx.WorktreePath != "" {
				qRel, relErr := filepath.Rel(appCtx.WorktreePath, logPath+".quarantine")
				if relErr != nil {
					return relErr
				}
				logRel, relErr := filepath.Rel(appCtx.WorktreePath, logPath)
				if relErr != nil {
					return relErr
				}
				msg := "ops: log-quarantine " + base
				if err := gc.CommitWorktreeOp(qRel, msg); err != nil {
					return err
				}
				if err := gc.CommitWorktreeOp(logRel, msg); err != nil {
					return err
				}
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "quarantined %s:%d\n", base, line)
			return nil
		},
	}
	cmd.Flags().StringVar(&logName, "log", "", "ops log basename (worker-id.log)")
	cmd.Flags().IntVar(&line, "line", 0, "1-based physical line number to quarantine")
	_ = cmd.MarkFlagRequired("log")
	_ = cmd.MarkFlagRequired("line")
	return cmd
}

func mapDoctorLoadError(err error) error {
	if err == nil {
		return nil
	}
	var located *ops.ParseLoadError
	if errors.As(err, &located) {
		if repair := located.RepairCommand(); repair != "" {
			return armerrors.Map("DOCTOR-1", located.Error(), []string{repair}, err)
		}
		return armerrors.Map("DOCTOR-1", err.Error(), []string{"arm doctor quarantine --log <file> --line <n>"}, err)
	}
	var newer *ops.NewerSchemaVersionError
	if errors.As(err, &newer) {
		return armerrors.Map("DOCTOR-1", err.Error(), []string{"arm version"}, err)
	}
	return err
}

// doctorCheckRow is the json/agent check object. Command builds the same
// shape in the doctor package; this type stays so the envelope marshal test
// can name it.
type doctorCheckRow struct {
	Check        string          `json:"check"`
	Severity     doctor.Severity `json:"severity"`
	Message      string          `json:"message"`
	Items        []string        `json:"items,omitempty"`
	VerboseItems []string        `json:"verbose_items,omitempty"`
	Explanation  string          `json:"explanation,omitempty"`
	Suggested    []string        `json:"suggested,omitempty"`
}

func doctorCheckGuidanceFor(f doctor.Finding, graph promotion.Graph, opts promotion.PlanOpts) (string, []string) {
	if f.Check == "D14" {
		return promotion.DoctorD14Guidance(f.Items, graph, opts)
	}
	return doctor.Guidance(f.Check)
}

func enrichD14TreeConsistency(report *doctor.Report, graph promotion.Graph) {
	if report == nil || graph == nil {
		return
	}
	doctor.FoldTree(report, promotion.TreeConsistencyViolations(graph))
}
