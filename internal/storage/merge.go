package storage

import (
	"encoding/json"
	"fmt"
	"os"
	"time"

	"ptp/internal/domain"
)

// LoadOutputFile reads a results file written by `ptp run` (for example one shard's).
func LoadOutputFile(path string) (*domain.TestResultsOutput, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	var out domain.TestResultsOutput
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	return &out, nil
}

// MergeOutputs combines the results of shards that ran in parallel into one run: counts and
// workers add up, the duration is the longest shard's (they ran side by side), failures are
// listed together, and each file keeps the newest timing (the shard that ran it has the
// higher count).
func MergeOutputs(outputs []*domain.TestResultsOutput) *domain.TestResultsOutput {
	merged := &domain.TestResultsOutput{
		Details: []domain.TestFailure{},
		Timings: map[string]*domain.TestTiming{},
	}
	var latest time.Time
	for _, out := range outputs {
		if out == nil {
			continue
		}
		m := out.Meta
		merged.Meta.TotalTestFiles += m.TotalTestFiles
		merged.Meta.FailedTestFiles += m.FailedTestFiles
		merged.Meta.PassedTestFiles += m.PassedTestFiles
		merged.Meta.FailedTestCases += m.FailedTestCases
		merged.Meta.Workers += m.Workers
		if m.DurationSeconds > merged.Meta.DurationSeconds {
			merged.Meta.DurationSeconds = m.DurationSeconds
			merged.Meta.Duration = m.Duration
		}
		if ts, err := time.Parse(time.RFC3339, m.Timestamp); err == nil && ts.After(latest) {
			latest = ts
			merged.Meta.Timestamp = m.Timestamp
		}
		merged.Details = append(merged.Details, out.Details...)
		for path, t := range out.Timings {
			if t == nil {
				continue
			}
			if prev, ok := merged.Timings[path]; !ok || t.Count >= prev.Count {
				cp := *t
				merged.Timings[path] = &cp
			}
		}
	}
	return merged
}
