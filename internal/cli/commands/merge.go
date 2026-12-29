package commands

import (
	"fmt"

	"ptp/internal/config"
	"ptp/internal/domain"
	"ptp/internal/storage"

	"github.com/spf13/cobra"
)

// MergeCommand combines the results files of sharded runs into the project's results file.
type MergeCommand struct {
	config  *config.Config
	storage *storage.JSONStorage
}

// NewMergeCommand creates a new MergeCommand
func NewMergeCommand(cfg *config.Config, st *storage.JSONStorage) *MergeCommand {
	return &MergeCommand{config: cfg, storage: st}
}

// Execute merges the given files and saves the result to storage/test-results.json.
func (mc *MergeCommand) Execute(cmd *cobra.Command, args []string) error {
	var outputs []*domain.TestResultsOutput
	for _, path := range args {
		out, err := storage.LoadOutputFile(path)
		if err != nil {
			return err
		}
		outputs = append(outputs, out)
	}

	merged := storage.MergeOutputs(outputs)
	if err := mc.storage.SaveOutput(merged); err != nil {
		return err
	}

	m := merged.Meta
	fmt.Printf("Merged %d results files into %s: %d test files, %d failed (%d test cases), longest shard %s\n",
		len(args), mc.config.GetOutputPath(), m.TotalTestFiles, m.FailedTestFiles, m.FailedTestCases, m.Duration)
	return nil
}
