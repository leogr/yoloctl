package timefmt

import (
	"testing"
	"time"
)

func TestClockAcrossDisplayMidnight(t *testing.T) {
	zone := time.FixedZone("display", -7*60*60)
	now := time.Date(2026, 12, 3, 0, 1, 0, 0, zone)
	t.Setenv("LC_TIME", "")
	t.Setenv("LANG", "")
	for _, locale := range []string{"", "C", "POSIX", "C.UTF-8"} {
		t.Setenv("LC_ALL", locale)
		for _, tc := range []struct {
			at   time.Time
			want string
		}{
			{now.Add(-3 * time.Minute), "2026-12-02 23:58"},
			{now.Add(-time.Minute), "00:00"},
			{now.AddDate(0, 0, 1), "2026-12-04 00:01"},
		} {
			if got := Clock(tc.at, now.UTC(), "15:04"); got != tc.want {
				t.Errorf("LC_ALL=%q at %v: got %q, want %q", locale, tc.at, got, tc.want)
			}
		}
	}
	if got := ClockWithToday(now, now, "15:04", "2006-01-02 15:04 MST"); got != "2026-12-03 00:01 display" {
		t.Errorf("intentional same-day layout = %q", got)
	}
}

func TestDateUsesEffectiveLocaleAndCachesCivilDay(t *testing.T) {
	original := shortDate
	t.Cleanup(func() {
		shortDate = original
		dates.Clear()
	})
	calls := map[string]int{}
	shortDate = func(civil time.Time, locale string) string {
		calls[locale]++
		if civil != time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC) {
			t.Errorf("date program received %v", civil)
		}
		switch locale {
		case "en_GB.UTF-8":
			return "02/12/2026"
		case "en_US.UTF-8":
			return "12/02/2026"
		}
		return ""
	}

	t.Setenv("LANG", "formatter-error")
	t.Setenv("LC_TIME", "en_US.UTF-8")
	t.Setenv("LC_ALL", "en_GB.UTF-8")
	at := time.Date(2026, 12, 2, 23, 58, 0, 0, time.FixedZone("display", -7*60*60))
	if got := Date(at); got != "02/12/2026" {
		t.Errorf("LC_ALL = %q", got)
	}
	if got := Date(at.Add(-time.Hour)); got != "02/12/2026" || calls["en_GB.UTF-8"] != 1 {
		t.Errorf("cached = %q with %d calls", got, calls["en_GB.UTF-8"])
	}
	t.Setenv("LC_ALL", "")
	if got := Date(at); got != "12/02/2026" {
		t.Errorf("LC_TIME = %q", got)
	}
	t.Setenv("LC_TIME", "")
	if got := Date(at); got != "2026-12-02" || calls["formatter-error"] != 1 {
		t.Errorf("failed formatter fallback = %q with %d calls", got, calls["formatter-error"])
	}
}
