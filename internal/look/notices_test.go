package look

import (
	"testing"
	"time"
)

func TestNoticeDayIsBeijings(t *testing.T) {
	now := time.Date(2026, 12, 25, 16, 30, 0, 0, time.UTC) // the 26th, past midnight there
	for _, c := range []struct {
		at   time.Time
		want string
	}{
		{time.Date(2026, 12, 25, 16, 5, 0, 0, time.UTC), "今天"},
		{time.Date(2026, 12, 25, 15, 55, 0, 0, time.UTC), "昨天"},
		{time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC), "12-20"},
		{time.Date(2025, 12, 20, 9, 0, 0, 0, time.UTC), "2025-12-20"},
	} {
		if got := (Look{}).NoticeDay(c.at, now); got != c.want {
			t.Errorf("%v: %q, want %q", c.at, got, c.want)
		}
	}
	veiled := Look{Veiled: true}
	if veiled.NoticeDay(now, now) != "" || veiled.NoticeSpoken("公告", "今天") != "" || veiled.NoticeWords() != (Notices{}) {
		t.Error("words behind the veil")
	}
}
