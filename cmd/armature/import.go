package main

import (
	"fmt"
	"os"

	"github.com/scullxbones/armature/internal/importbf"
	"github.com/scullxbones/armature/internal/ops"
	"github.com/spf13/cobra"
)

func newImportCmd() *cobra.Command {
	var source string
	var dryRun bool

	cmd := &cobra.Command{
		Use:   "import <file>",
		Short: "Import issues from a CSV or JSON file",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runImport(cmd, args[0], source, dryRun)
		},
	}

	cmd.Flags().StringVar(&source, "source", "", "source ID to link imported items to")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "show what would be imported without writing ops")

	return cmd
}

func runImport(cmd *cobra.Command, filePath, source string, dryRun bool) error {
	data, err := os.ReadFile(filePath) //nolint:gosec // G304: filePath is a user-supplied import file argument
	if err != nil {
		return fmt.Errorf("read file: %w", err)
	}
	line, err := importbf.Run(filePath, data, source, dryRun, importFormat(cmd, dryRun), func() (int64, string, func(ops.Op) error, error) {
		return openImportLog(cmd)
	})
	if err != nil {
		return err
	}
	fmt.Fprintln(cmd.OutOrStdout(), line)
	return nil
}

func importFormat(cmd *cobra.Command, dryRun bool) string {
	if dryRun {
		format, _ := cmd.Flags().GetString("format")
		return format
	}
	format, _ := cmd.Root().PersistentFlags().GetString("format")
	return format
}

func openImportLog(cmd *cobra.Command) (int64, string, func(ops.Op) error, error) {
	state := mustState(cmd)
	workerID, logPath, err := resolveWorkerAndLogCmd(cmd)
	if err != nil {
		return 0, "", nil, err
	}
	return nowEpoch(), workerID, func(op ops.Op) error {
		return appendLowStakesOp(state, logPath, op)
	}, nil
}
