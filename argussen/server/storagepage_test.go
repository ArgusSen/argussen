package main

import "testing"

// The storage page must not wait for the network drive: the estimate comes from the sizes measured in the
// background, and ArgusSen's own use is -1 ("measuring") until the first background measurement is done.
func TestStoragePageUsesBackgroundMeasurements(t *testing.T) {
	s := newTestServer(t)
	minuteSizes.Store("a", [2]int64{1e6, 10e6}) // 1 MB SD and 10 MB HD per minute
	minuteSizes.Store("b", [2]int64{0, 0})
	t.Cleanup(func() { minuteSizes.Delete("a"); minuteSizes.Delete("b") })
	got := s.estimateGB(Retention{SubDays: 1, MainHours: 1})
	if want := 2.0; got != want { // 1 MB × 1440 + 10 MB × 60 = 2.04 GB
		t.Errorf("estimate from the measured sizes: want %v GB, got %v", want, got)
	}
	old := usage.Load()
	usage.Store(-1)
	t.Cleanup(func() { usage.Store(old) })
	if v := currentUsedGB(); v != -1 {
		t.Errorf("before the first background measurement the use must be unknown (-1), got %v", v)
	}
	usage.Store(457e9)
	if v := currentUsedGB(); v != 457 {
		t.Errorf("want 457 GB, got %v", v)
	}
}
