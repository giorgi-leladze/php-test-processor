package discovery

import (
	"fmt"
	"sort"
	"testing"

	"ptp/internal/domain"
)

func TestParseShard(t *testing.T) {
	if sh, err := ParseShard(""); err != nil || sh != nil {
		t.Fatalf("empty shard: got %v, %v", sh, err)
	}
	sh, err := ParseShard("2/4")
	if err != nil || sh.Index != 2 || sh.Total != 4 {
		t.Fatalf("2/4: got %+v, %v", sh, err)
	}
	for _, bad := range []string{"0/4", "5/4", "1/0", "a/b", "1", "1/2/3"} {
		if _, err := ParseShard(bad); err == nil {
			t.Errorf("%q: expected an error", bad)
		}
	}
}

func files(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("tests/F%03dTest.php", i)
	}
	return out
}

func TestShardsCoverEveryFileExactlyOnce(t *testing.T) {
	tests := files(101)
	timings := map[string]*domain.TestTiming{}
	for i, path := range tests {
		if i%3 != 0 { // some files have no history
			timings[path] = &domain.TestTiming{Count: 1, Avg: float64(i%17) + 0.5}
		}
	}

	seen := map[string]int{}
	for k := 1; k <= 4; k++ {
		for _, path := range (Shard{Index: k, Total: 4}).Select(tests, timings) {
			seen[path]++
		}
	}
	if len(seen) != len(tests) {
		t.Fatalf("covered %d of %d files", len(seen), len(tests))
	}
	for path, n := range seen {
		if n != 1 {
			t.Errorf("%s ran %d times", path, n)
		}
	}
}

func TestShardsBalanceByDuration(t *testing.T) {
	tests := files(40)
	timings := map[string]*domain.TestTiming{}
	var total float64
	for i, path := range tests {
		d := 1.0
		if i < 4 {
			d = 30 // a few slow files
		}
		timings[path] = &domain.TestTiming{Count: 1, Avg: d}
		total += d
	}

	var loads []float64
	for k := 1; k <= 4; k++ {
		var load float64
		for _, path := range (Shard{Index: k, Total: 4}).Select(tests, timings) {
			load += timings[path].Avg
		}
		loads = append(loads, load)
	}
	sort.Float64s(loads)
	if loads[3]-loads[0] > 1 {
		t.Fatalf("unbalanced shards: %v (total %.0f)", loads, total)
	}
}

func TestShardWithoutHistoryIsAnEvenSplit(t *testing.T) {
	tests := files(10)
	for k := 1; k <= 3; k++ {
		n := len((Shard{Index: k, Total: 3}).Select(tests, nil))
		if n < 3 || n > 4 {
			t.Errorf("shard %d/3 got %d of 10 files", k, n)
		}
	}
}

func TestSingleShardRunsEverything(t *testing.T) {
	tests := files(5)
	if got := (Shard{Index: 1, Total: 1}).Select(tests, nil); len(got) != 5 {
		t.Fatalf("got %d files", len(got))
	}
}
