package spaceview

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/leogr/yoloctl/internal/spacetelemetry"
	"github.com/leogr/yoloctl/internal/timefmt"
)

const gibBytes = 1 << 30

// The figures leogr reported for his data disk (TASK.md), as the data
// report would return them.
func reportedDataDisk(at time.Time) string {
	gib := func(n float64) uint64 { return uint64(n * gibBytes) }
	return fmt.Sprintf(`{"measured_at":%q,"data":{"total":%d,"free":%d,"used":%d},
"accounts":[{"account":"main","agent":"codex","bytes":%d},{"account":"main","agent":"claude","bytes":%d},
{"account":"nino","agent":"codex","bytes":%d},{"account":"main","agent":"agy","bytes":%d},{"account":"main","agent":"opencode","bytes":%d}],
"declarations":40960,"other":%d,"errors":[]}`, at.Format(time.RFC3339), gib(9.7), gib(1.7), gib(8),
		gib(4.3), gib(1.7), gib(0.9), gib(0.3), gib(0.2), gib(0.6))
}

func TestDataDiskPopupRanksWhoFillsIt(t *testing.T) {
	t.Setenv("LC_ALL", "C")
	m := diskPlanModel(t, 112, 70, diskPlanInventory())
	at := m.now.Add(-time.Minute)
	var ran [][]string
	m.opts.Run = func(_ context.Context, args ...string) ([]byte, error) {
		ran = append(ran, args)
		return []byte(reportedDataDisk(at)), nil
	}
	m.openDisk()
	m.View()
	if loading := m.last.c.plain(); !strings.Contains(loading, "measuring what fills it") || !strings.Contains(loading, "@personal") {
		t.Fatalf("loading:\n%s", loading)
	}
	m.Update(m.popup.cmd())
	m.View()
	// Redraws and new frames never measure again.
	now := m.now
	m.Update(frameMsg(spacetelemetry.Frame{Kind: spacetelemetry.KindInventory, At: m.now, Inventory: diskPlanInventory()}))
	m.now = now
	m.View()
	m.View()
	if want := []string{"space", "storage", "dev", "--disk", "data", "--json"}; len(ran) != 1 || !slices.Equal(ran[0], want) {
		t.Fatalf("ran %v", ran)
	}
	screen := m.last.c.plain()
	order := []string{"What fills it", "measured " + timefmt.Clock(at.Local(), m.now, "15:04:05"), "4.3 GiB", "@main / codex", "@main / claude",
		"@nino / codex", "other data and filesystem reserve", "@main / agy", "@main / opencode", "declarations", "space, box and account settings",
		"Holds accounts and box settings", "Accounts", "@personal", "observed 16:05 by conductor", "yoloctl space storage dev --disk data --json"}
	rest := screen
	for _, want := range order {
		i := strings.Index(rest, want)
		if i < 0 {
			t.Fatalf("popup lacks %q after the rows before it:\n%s", want, screen)
		}
		rest = rest[i+len(want):]
	}
	if !strings.Contains(screen, "▪") {
		t.Errorf("a wide popup has no size bars:\n%s", screen)
	}
}

func TestDataDiskPopupKeepsSizesVisibleWhenNarrow(t *testing.T) {
	t.Setenv("LC_ALL", "C")
	m := diskPlanModel(t, 44, 70, diskPlanInventory())
	m.opts.Run = func(context.Context, ...string) ([]byte, error) {
		return []byte(`{"measured_at":"2026-10-27T20:00:00Z","data":{"total":10737418240,"free":2147483648,"used":8589934592},
"accounts":[{"account":"a-long-account-name-for-review","agent":"opencode","bytes":209715200}],
"declarations":40960,"other":1073741824,"errors":[]}`), nil
	}
	m.openDisk()
	m.Update(m.popup.cmd())
	m.View()
	screen := m.last.c.plain()
	rows := strings.Split(screen, "\n")
	found := false
	for i, row := range rows {
		if strings.Contains(row, "200 MiB") {
			found = true
			if !strings.Contains(row, "@a-long") || i+1 >= len(rows) || !strings.Contains(rows[i+1], "opencode") {
				t.Fatalf("the owner should wrap beneath its size:\n%s", screen)
			}
		}
	}
	if !found || strings.Contains(screen, "▪") {
		t.Fatalf("narrow popup (size missing or bars kept):\n%s", screen)
	}
}

func TestDataDiskPopupShowsWhatWasNotMeasured(t *testing.T) {
	t.Setenv("LC_ALL", "C")
	m := diskPlanModel(t, 112, 70, diskPlanInventory())
	m.opts.Run = func(context.Context, ...string) ([]byte, error) {
		return []byte(`{"measured_at":"2026-10-27T20:00:00Z","data":{"total":10737418240,"free":2147483648,"used":8589934592},
"accounts":[{"account":"main","agent":"codex","bytes":0},{"account":"slow","agent":"claude","bytes":null,"reason":"not measured within its share of the one-minute budget"}],
"declarations":null,"other":null,"other_reason":"not every part was measured",
"errors":[{"item":"declarations","reason":"could not read it: input/output error"}]}`), nil
	}
	m.openDisk()
	m.Update(m.popup.cmd())
	m.View()
	screen := m.last.c.plain()
	for _, want := range []string{"—  ", "@slow / claude", "unavailable: not measured within its share of the one-minute budget",
		"declarations", "unavailable: not every part was measured", "other data and filesystem reserve",
		"unavailable: declarations: could not read it: input/output error", "@personal", "observed 16:05 by conductor"} {
		if !strings.Contains(screen, want) {
			t.Errorf("popup lacks %q:\n%s", want, screen)
		}
	}
	// A measured zero is a size; an unmeasured owner shows a dash and why.
	rows := strings.Split(screen, "\n")
	for i, row := range rows {
		switch {
		case strings.Contains(row, "@main / codex") && !strings.Contains(row, "     0 B  "):
			t.Errorf("measured zero shown as unknown: %q", row)
		case strings.Contains(row, "@slow / claude") && (!strings.Contains(row, "—  ") || i+1 == len(rows) || !strings.Contains(rows[i+1], "unavailable: not measured")):
			t.Errorf("unmeasured owner without its dash and reason beneath:\n%s", screen)
		}
	}
}

func TestDataDiskPopupIgnoresAReplacedPopupsReply(t *testing.T) {
	m := diskPlanModel(t, 112, 70, diskPlanInventory())
	m.opts.Run = func(_ context.Context, args ...string) ([]byte, error) {
		return []byte(reportedDataDisk(m.now)), nil
	}
	m.openDisk()
	stale := m.popup.cmd
	m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEscape}))
	m.openSystemDisk()
	m.Update(stale())
	m.View()
	if m.popup == nil || m.popup.title != "system disk" || !m.popup.loading || strings.Contains(m.last.c.plain(), "@main / codex") {
		t.Fatalf("a closed popup's reply reached the system disk popup:\n%s", m.last.c.plain())
	}
}

func TestDataDiskPopupSizesReadAsBytesAndTiesUseTheName(t *testing.T) {
	for v, want := range map[uint64]string{0: "0 B", 512: "512 B", 40960: "40 KiB", 1536: "1.5 KiB", 966367641: "922 MiB", 4617089843: "4.3 GiB"} {
		if got := binaryBytes(v); got != want {
			t.Errorf("binaryBytes(%d) = %q, want %q", v, got, want)
		}
	}
	m := diskPlanModel(t, 112, 70, diskPlanInventory())
	m.opts.Run = func(context.Context, ...string) ([]byte, error) {
		return []byte(`{"measured_at":"2026-10-27T20:00:00Z","data":{"total":10737418240,"free":2147483648,"used":8589934592},
"accounts":[{"account":"zed","agent":"codex","bytes":4096},{"account":"amy","agent":"codex","bytes":4096}],
"declarations":4096,"other":8589922304,"errors":[]}`), nil
	}
	m.openDisk()
	m.Update(m.popup.cmd())
	m.View()
	screen := m.last.c.plain()
	amy, zed, decl := strings.Index(screen, "@amy / codex"), strings.Index(screen, "@zed / codex"), strings.Index(screen, "declarations  space")
	if amy < 0 || zed < 0 || decl < 0 || amy > zed || zed > decl {
		t.Fatalf("equal sizes not ordered by displayed name (@amy, @zed, declarations):\n%s", screen)
	}
}
