package spaceview

import (
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/spacetelemetry"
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
