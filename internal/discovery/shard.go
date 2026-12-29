package discovery

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"ptp/internal/domain"
)

// Shard is one of Total groups of test files (Index is 1-based), so a suite can be split
// across several machines that each run `ptp run --shard k/n`.
type Shard struct {
	Index int
	Total int
}

// ParseShard reads "k/n", for example "2/4". An empty string means no sharding.
func ParseShard(s string) (*Shard, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, nil
	}
	parts := strings.Split(s, "/")
	if len(parts) != 2 {
		return nil, fmt.Errorf("invalid --shard %q: expected k/n, e.g. 1/4", s)
	}
	index, err1 := strconv.Atoi(strings.TrimSpace(parts[0]))
	total, err2 := strconv.Atoi(strings.TrimSpace(parts[1]))
	if err1 != nil || err2 != nil || total < 1 || index < 1 || index > total {
		return nil, fmt.Errorf("invalid --shard %q: expected k/n with 1 <= k <= n", s)
	}
	return &Shard{Index: index, Total: total}, nil
}

// Select returns this shard's test files. Every shard computes the same split from the same
// inputs, so the shards together run every file exactly once.
//
// Files are balanced by their historical duration (longest first, each to the least loaded
// shard). A file with no history counts as the median known duration, or 1s when nothing is
// known, which makes a first run a plain even split.
func (sh Shard) Select(tests []string, timings map[string]*domain.TestTiming) []string {
	if sh.Total <= 1 {
		return tests
	}

	fallback := medianDuration(tests, timings)
	weight := func(path string) float64 {
		if t, ok := timings[path]; ok && t != nil && t.Avg > 0 {
			return t.Avg
		}
		return fallback
	}

	ordered := append([]string(nil), tests...)
	sort.SliceStable(ordered, func(i, j int) bool {
		wi, wj := weight(ordered[i]), weight(ordered[j])
		if wi != wj {
			return wi > wj
		}
		return ordered[i] < ordered[j]
	})

	loads := make([]float64, sh.Total)
	var selected []string
	for _, path := range ordered {
		target := 0
		for i := 1; i < sh.Total; i++ {
			if loads[i] < loads[target] {
				target = i
			}
		}
		loads[target] += weight(path)
		if target == sh.Index-1 {
			selected = append(selected, path)
		}
	}
	sort.Strings(selected)
	return selected
}

func medianDuration(tests []string, timings map[string]*domain.TestTiming) float64 {
	var known []float64
	for _, path := range tests {
		if t, ok := timings[path]; ok && t != nil && t.Avg > 0 {
			known = append(known, t.Avg)
		}
	}
	if len(known) == 0 {
		return 1
	}
	sort.Float64s(known)
	return known[len(known)/2]
}
