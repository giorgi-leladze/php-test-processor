package storage

import (
	"testing"

	"ptp/internal/domain"
)

func TestMergeOutputs(t *testing.T) {
	a := &domain.TestResultsOutput{
		Meta: domain.TestResultsMeta{
			TotalTestFiles: 3, FailedTestFiles: 1, PassedTestFiles: 2, FailedTestCases: 2,
			Duration: "1m0s", DurationSeconds: 60, Workers: 2, Timestamp: "2026-12-29T10:00:00Z",
		},
		Details: []domain.TestFailure{{FilePath: "tests/ATest.php"}},
		Timings: map[string]*domain.TestTiming{
			"tests/ATest.php": {Count: 5, Avg: 2}, // ran here
			"tests/BTest.php": {Count: 3, Avg: 9}, // history only
		},
	}
	b := &domain.TestResultsOutput{
		Meta: domain.TestResultsMeta{
			TotalTestFiles: 2, PassedTestFiles: 2,
			Duration: "1m30s", DurationSeconds: 90, Workers: 2, Timestamp: "2026-12-29T10:00:30Z",
		},
		Timings: map[string]*domain.TestTiming{
			"tests/ATest.php": {Count: 4, Avg: 1}, // history only
			"tests/BTest.php": {Count: 4, Avg: 7}, // ran here
			"tests/CTest.php": {Count: 1, Avg: 3}, // new file
		},
	}

	m := MergeOutputs([]*domain.TestResultsOutput{a, b})

	if m.Meta.TotalTestFiles != 5 || m.Meta.FailedTestFiles != 1 || m.Meta.PassedTestFiles != 4 || m.Meta.FailedTestCases != 2 {
		t.Fatalf("counts: %+v", m.Meta)
	}
	if m.Meta.DurationSeconds != 90 || m.Meta.Duration != "1m30s" || m.Meta.Workers != 4 {
		t.Fatalf("duration/workers: %+v", m.Meta)
	}
	if m.Meta.Timestamp != "2026-12-29T10:00:30Z" {
		t.Fatalf("timestamp: %s", m.Meta.Timestamp)
	}
	if len(m.Details) != 1 {
		t.Fatalf("details: %v", m.Details)
	}
	if got := m.Timings["tests/ATest.php"]; got.Count != 5 || got.Avg != 2 {
		t.Errorf("A timing: %+v", got)
	}
	if got := m.Timings["tests/BTest.php"]; got.Count != 4 || got.Avg != 7 {
		t.Errorf("B timing: %+v", got)
	}
	if _, ok := m.Timings["tests/CTest.php"]; !ok {
		t.Errorf("C timing missing")
	}
}
