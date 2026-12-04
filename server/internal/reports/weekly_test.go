package reports

import (
	"testing"
	"time"
)

func TestLastWeek(t *testing.T) {
	loc, _ := time.LoadLocation("Asia/Kolkata")
	cases := []time.Time{
		time.Date(2026, 12, 7, 9, 30, 0, 0, loc),  // Monday
		time.Date(2026, 12, 13, 23, 0, 0, 0, loc), // Sunday
		time.Date(2026, 12, 10, 0, 0, 0, 0, loc),  // Thursday
	}
	wantStart := []string{"2026-11-30", "2026-11-30", "2026-11-30"}
	for i, now := range cases {
		s, e := LastWeek(now, loc)
		if s.Format("2006-01-02") != wantStart[i] || e.Sub(s) != 7*24*time.Hour || s.Weekday() != time.Monday {
			t.Errorf("%s: got %s..%s", now, s, e)
		}
	}
}
