package main

import (
	"bufio"
	"fmt"
	"strings"

	"github.com/scullxbones/armature/internal/adapters"
	"github.com/scullxbones/armature/internal/ops"
	"github.com/spf13/cobra"
)

func newPushOpsCmd() *cobra.Command {
	var overrideValidate bool
	var reason string

	cmd := &cobra.Command{
		Use:   "push-ops",
		Short: "Push ops logs to the remote _armature branch",
		Long: `Push the _armature branch (which contains ops logs) to the remote repository.

Before the push, this command rebases onto the current origin/_armature tip and
runs the same fail-closed graph validation as arm validate --ci / make validate-graph.
A dirty graph (errors or warnings, including W1 scope overlap) refuses the push,
prints the findings, and exits non-zero.

The escape hatch is --override-validate --reason <text>. It requires a controlling
terminal, records skipped_validate_gate, and is never a green publish. Skills must
not name this flag.`,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if overrideValidate && strings.TrimSpace(reason) == "" {
				return fmt.Errorf("--override-validate requires --reason")
			}

			state := mustState(cmd)
			ctx := state.ctx
			skipValidate := false
			if overrideValidate {
				if err := recordPublishValidateOverride(cmd, state, reason); err != nil {
					return err
				}
				skipValidate = true
			}

			gc := opsPublishGit(ctx, worktreeGit(ctx))
			if gc == nil {
				repoPath, _ := cmd.Root().PersistentFlags().GetString("repo")
				if repoPath == "" {
					repoPath = "."
				}
				gc = adapters.New(repoPath)
			}

			format, _ := cmd.Root().PersistentFlags().GetString("format")

			proofRef, proofErr := landProofPublishRef(envFrom(cmd))
			if proofErr != nil {
				return proofErr
			}
			if proofRef != "" {
				if err := gc.Push("refs/heads/_armature:" + proofRef); err != nil {
					return wrapOpsPublishFailure("PUSH-OPS-1", newOpsPublishError(fmt.Errorf("push-ops: proof publish failed: %w", err)))
				}
				if isStructuredFormat(format) {
					_, _ = fmt.Fprintf(cmd.OutOrStdout(), "{\"status\":\"pushed\",\"branch\":%q}\n", proofRef)
				} else {
					_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Pushed %s; origin/_armature unchanged\n", proofRef)
				}
				return nil
			}

			if err := pushOpsBranchAfter(ctx, gc, state.tracker, publishValidateAfterIntegrate(ctx, gc, skipValidate), skipValidate); err != nil {
				code := "PUSH-OPS-1"
				if strings.Contains(err.Error(), "push refused: validation") {
					code = "PUSH-OPS-2"
				}
				return wrapOpsPublishFailure(code, newOpsPublishError(fmt.Errorf("push-ops: push failed: %w", err)))
			}

			if isStructuredFormat(format) {
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), `{"status":"pushed","branch":"_armature"}`+"\n")
			} else {
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Pushed _armature branch to remote\n")
			}
			return nil
		},
	}

	cmd.Flags().BoolVar(&overrideValidate, "override-validate", false,
		"Human escape hatch: publish despite a dirty graph. Requires --reason and a TTY. Never green.")
	cmd.Flags().StringVar(&reason, "reason", "", "Recorded reason for --override-validate")
	return cmd
}

// landProofPublishRef returns the throwaway ref for a workflow_dispatch proof
// run. Unset means publish origin/_armature. Any other shape is refused so
// the variable cannot retarget main or _armature.
func landProofPublishRef(env Env) (string, error) {
	ref := strings.TrimSpace(envLookup(env, "ARM_LAND_PROOF_REF"))
	if ref == "" {
		return "", nil
	}
	const prefix = "refs/heads/_armature-ci-proof/"
	id, ok := strings.CutPrefix(ref, prefix)
	if !ok || !proofRefID(id) {
		return "", fmt.Errorf("ARM_LAND_PROOF_REF must be refs/heads/_armature-ci-proof/<id>")
	}
	return ref, nil
}

func proofRefID(id string) bool {
	if id == "" || len(id) > 128 {
		return false
	}
	for i, r := range id {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case i > 0 && (r == '.' || r == '_' || r == '-'):
		default:
			return false
		}
	}
	return true
}

func recordPublishValidateOverride(cmd *cobra.Command, state *executionState, reason string) error {
	nonInteractive, err := cmd.Root().PersistentFlags().GetBool("non-interactive")
	if err != nil {
		return fmt.Errorf("non-interactive flag: %w", err)
	}
	if nonInteractive {
		return fmt.Errorf("publish validate override requires a controlling terminal")
	}
	tty, err := openControllingTTY(cmd)
	if err != nil {
		return fmt.Errorf("publish validate override requires a controlling terminal")
	}
	defer func() {
		if tty != nil {
			_ = tty.Close() //nolint:errcheck // closing the publish-validate confirmation terminal is not actionable
		}
	}()

	_, _ = fmt.Fprintf(tty, "WARNING: --override-validate publishes a graph that arm validate --ci / make validate-graph would reject. This is never green.\n")
	_, _ = fmt.Fprintf(tty, "Type OVERRIDE-VALIDATE to confirm: ")
	line, err := bufio.NewReader(tty).ReadString('\n')
	if err != nil {
		return fmt.Errorf("read confirmation: %w", err)
	}
	if strings.TrimSpace(line) != "OVERRIDE-VALIDATE" {
		return fmt.Errorf("typed confirmation does not match OVERRIDE-VALIDATE")
	}

	ctx := state.ctx
	workerID, logPath, err := resolveWorkerAndLogCmd(cmd)
	if err != nil {
		return fmt.Errorf("worker not initialized: %w", err)
	}
	op := ops.Op{
		Type:      ops.OpNote,
		TargetID:  "push-ops",
		Timestamp: nowEpoch(),
		WorkerID:  workerID,
		Payload: ops.Payload{
			Msg:                 "publish validate override: " + reason,
			Rationale:           reason,
			SkippedValidateGate: true,
		},
	}
	if err := appendOp(ctx, logPath, op); err != nil {
		return err
	}
	return nil
}
