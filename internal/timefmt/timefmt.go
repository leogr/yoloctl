// Package timefmt formats dates and clocks at human display boundaries.
package timefmt

import (
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

const isoDate = "2006-01-02"

// Clock keeps the clock layout and includes a short date outside today.
// The timestamp's location determines the calendar day for both times.
func Clock(at, now time.Time, layout string) string {
	return ClockWithToday(at, now, layout, layout)
}

// ClockWithToday also preserves a view's intentional same-day layout.
func ClockWithToday(at, now time.Time, layout, today string) string {
	year, month, day := at.Date()
	y, m, d := now.In(at.Location()).Date()
	if at.IsZero() || (year == y && month == m && day == d) {
		return at.Format(today)
	}
	return Date(at) + " " + at.Format(layout)
}

type dateKey struct {
	locale string
	iso    string
}

var (
	dates     sync.Map // dateKey to func() string
	shortDate = systemDate
)

// Date formats the civil date in at's location using the renderer's locale.
func Date(at time.Time) string {
	locale := os.Getenv("LC_ALL")
	if locale == "" {
		locale = os.Getenv("LC_TIME")
	}
	if locale == "" {
		locale = os.Getenv("LANG")
	}
	iso := at.Format(isoDate)
	if locale == "" || locale == "C" || locale == "POSIX" || strings.HasPrefix(locale, "C.") {
		return iso
	}

	key := dateKey{locale: locale, iso: iso}
	if result, ok := dates.Load(key); ok {
		return result.(func() string)()
	}
	first := sync.OnceValue(func() string {
		year, month, day := at.Date()
		civil := time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
		if date := shortDate(civil, locale); date != "" {
			return date
		}
		return iso
	})
	result, _ := dates.LoadOrStore(key, first)
	return result.(func() string)()
}

func systemDate(civil time.Time, locale string) string {
	seconds := strconv.FormatInt(civil.Unix(), 10)
	args := []string{"-u", "-d", "@" + seconds, "+%x"}
	if runtime.GOOS == "darwin" {
		args = []string{"-u", "-r", seconds, "+%x"}
	}
	cmd := exec.Command("/bin/date", args...)
	cmd.Env = append(os.Environ(), "LC_ALL="+locale)
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}
