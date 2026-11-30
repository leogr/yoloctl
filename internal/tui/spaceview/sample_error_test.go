package spaceview

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/spacetelemetry"
	"github.com/leogr/yoloctl/pkg/prettylog"
)

// A box whose sample turns into an error keeps no rates from before it: its
// card says "metrics unavailable", and the VM gauge, list, pipes, ports and
// CPU order read the same live values.
func TestSampleErrorDropsTheBoxRates(t *testing.T) {
	d := newData()
	d.applyInventory(fixtureStart, &spacetelemetry.Inventory{Boxes: []spacetelemetry.Box{{Name: "b", State: "running", Runtime: "running", Session: "running"}}})
	samples := []spacetelemetry.BoxSample{
		{Container: "c1", CPUUsec: 0, NetRx: 0, NetTx: 0},
		{Container: "c1", CPUUsec: 500_000, NetRx: 4096, NetTx: 2048},
		{Container: "c1", Error: "cgroup gone"},
	}
	for i, s := range samples {
		d.applySample(fixtureStart.Add(time.Duration(i+1)*time.Second), &spacetelemetry.Sample{Uptime: float64(i + 1), Boxes: map[string]spacetelemetry.BoxSample{"b": s}})
		b := d.boxes["b"]
		if i == 1 && (!b.Rated || b.CPU == 0 || b.NetRx == 0) {
			t.Fatalf("fixture: no rates before the error: %+v", *b)
		}
	}
	b := d.boxes["b"]
	if b.Err == "" || b.Rated || b.CPU != 0 || b.NetRx != 0 || b.NetTx != 0 || b.IORead != 0 || b.IOWrite != 0 {
		t.Fatalf("after the error: err=%q rated=%v cpu=%v net=%v/%v io=%v/%v", b.Err, b.Rated, b.CPU, b.NetRx, b.NetTx, b.IORead, b.IOWrite)
	}
}

// Both disks crossing in one sample: each gets its own toast, the critical
// one first with its kind, the warning when it expires (the last event used
// to replace the others, and the replaced disk, counted as toasted, never
// showed).
func TestOneFrameEventsToastInTurn(t *testing.T) {
	m := fixtureModel(t, 140, 60)
	m.View()
	s := fixtureSample(41)
	s.SystemDisk = &spacetelemetry.Usage{Total: gib30, Free: 3 << 30} // warn
	s.Disk = &spacetelemetry.Usage{Total: 64 << 30, Free: 1 << 30}    // critical
	m.Update(frameMsg(spacetelemetry.Frame{Kind: spacetelemetry.KindSample, At: fixtureStart.Add(41 * time.Second), Sample: s}))
	if m.toast == nil || !m.toast.bad || !strings.Contains(m.toast.text, "data disk") {
		t.Fatalf("first toast %+v, want the data disk's critical one", m.toast)
	}
	m.Update(tickMsg(m.toast.until))
	if m.toast == nil || m.toast.bad || m.toast.kind != prettylog.KindWarn || !strings.Contains(m.toast.text, "system disk low") {
		t.Fatalf("second toast %+v, want the system disk's warning", m.toast)
	}
	m.Update(tickMsg(m.toast.until))
	if m.toast != nil {
		t.Fatalf("a third toast %+v", m.toast)
	}
}

// Each warning of one sample is readable in the rendered footer at common
// widths, through expiry (a joined toast was clipped behind the key hints).
func TestOneFrameDiskWarningsReachTheFooter(t *testing.T) {
	for _, w := range []int{80, 120, 200} {
		t.Run(fmt.Sprint(w), func(t *testing.T) {
			m := fixtureModel(t, w, 30)
			m.View()
			s := fixtureSample(41)
			s.SystemDisk = &spacetelemetry.Usage{Total: gib30, Free: 3 << 30}
			s.Disk = &spacetelemetry.Usage{Total: 64 << 30, Free: 1 << 30}
			m.Update(frameMsg(spacetelemetry.Frame{Kind: spacetelemetry.KindSample, At: fixtureStart.Add(41 * time.Second), Sample: s}))
			start := m.now
			var footers []string
			for i := 0; i <= 12; i++ {
				m.Update(tickMsg(start.Add(time.Duration(i) * time.Second)))
				m.View()
				lines := strings.Split(m.last.c.plain(), "\n")
				footers = append(footers, lines[len(lines)-1])
			}
			seen := strings.Join(footers, "\n")
			for _, name := range []string{"data disk almost full", "system disk low"} {
				if !strings.Contains(seen, name) {
					t.Errorf("the footer never shows %q: %q", name, footers)
				}
			}
		})
	}
}

// Severity, not text, orders one frame's toasts; a newer frame's events
// replace those still waiting instead of queueing behind them.
func TestToastsInTurnFollowSeverityAndTheNewestFrame(t *testing.T) {
	m := fixtureModel(t, 140, 60)
	m.View()
	m.sayEvents([]event{
		{text: "a notice"},
		{text: "b warning", warn: true},
		{text: "z critical", bad: true},
	})
	var shown []string
	for m.toast != nil {
		shown = append(shown, m.toast.text)
		if len(shown) == 1 {
			// A newer frame before the first expires: it replaces what waits.
			m.sayEvents([]event{{box: "coder", text: "stopped"}})
			shown = append(shown, m.toast.text)
		}
		m.Update(tickMsg(m.toast.until))
	}
	if want := []string{"z critical", "coder stopped"}; fmt.Sprint(shown) != fmt.Sprint(want) {
		t.Fatalf("toasts %q, want %q", shown, want)
	}
	m.sayEvents([]event{{text: "a notice"}, {text: "b warning", warn: true}, {text: "z critical", bad: true}})
	var order []string
	for m.toast != nil {
		order = append(order, m.toast.text)
		m.Update(tickMsg(m.toast.until))
	}
	if want := []string{"z critical", "b warning", "a notice"}; fmt.Sprint(order) != fmt.Sprint(want) {
		t.Fatalf("order %q, want %q", order, want)
	}
}
