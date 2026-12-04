package forecast

import (
	"testing"
	"time"
)

func series(start time.Time, hours int, from, perDay float64) []point {
	var pts []point
	for h := 0; h <= hours; h++ {
		pts = append(pts, point{t: start.Add(time.Duration(h) * time.Hour), v: from + perDay*float64(h)/24})
	}
	return pts
}

func TestFitPredictsFullDate(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	// 3 days of history, 80% -> 86%, +2 points/day: 14% left = 7 days.
	f := Fit(series(now.Add(-72*time.Hour), 72, 80, 2), now)
	if f.DaysUntilFull == nil {
		t.Fatalf("expected a prediction, got status %s", f.Status)
	}
	if d := *f.DaysUntilFull; d < 6.9 || d > 7.1 {
		t.Fatalf("days until full = %.2f, want ~7", d)
	}
	if f.Status != "WARNING" {
		t.Fatalf("status = %s, want WARNING", f.Status)
	}
	if f.GrowthPerDay < 1.99 || f.GrowthPerDay > 2.01 {
		t.Fatalf("growth = %.2f, want 2", f.GrowthPerDay)
	}
}

func TestFitStableAndLearning(t *testing.T) {
	now := time.Now()
	if f := Fit(series(now.Add(-72*time.Hour), 72, 40, 0), now); f.Status != "STABLE" || f.DaysUntilFull != nil {
		t.Fatalf("flat disk: status %s", f.Status)
	}
	if f := Fit(series(now.Add(-72*time.Hour), 72, 60, -1), now); f.Status != "STABLE" {
		t.Fatalf("shrinking disk: status %s", f.Status)
	}
	if f := Fit(series(now.Add(-6*time.Hour), 6, 50, 20), now); f.Status != "LEARNING" {
		t.Fatalf("6h of history: status %s, want LEARNING", f.Status)
	}
}
