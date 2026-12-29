package storage

import (
	"math"
	"testing"
)

func TestUpdateAverageEvensOutTheFirstRuns(t *testing.T) {
	avg := updateAverage(0, 0, 10) // first run
	if avg != 10 {
		t.Fatalf("first run: got %v", avg)
	}
	avg = updateAverage(avg, 1, 20) // second run: plain average
	if avg != 15 {
		t.Fatalf("second run: got %v", avg)
	}
}

func TestUpdateAverageFollowsATestThatGotSlower(t *testing.T) {
	// 50 runs at 10s, then the test takes 30s.
	avg, count := 0.0, 0
	for ; count < 50; count++ {
		avg = updateAverage(avg, count, 10)
	}
	for i := 0; i < 5; i++ {
		avg = updateAverage(avg, count, 30)
		count++
	}
	// A plain running average would still be about 11s here.
	if avg < 26 {
		t.Fatalf("after 5 slow runs the average is %.1fs, want close to 30s", avg)
	}
}

func TestUpdateAverageIsStableForAStableTest(t *testing.T) {
	avg, count := 0.0, 0
	for ; count < 100; count++ {
		avg = updateAverage(avg, count, 7)
	}
	if math.Abs(avg-7) > 1e-9 {
		t.Fatalf("got %v", avg)
	}
}
