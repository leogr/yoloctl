package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/leogr/yoloctl/internal/spacetelemetry"
	"github.com/leogr/yoloctl/internal/timefmt"
)

// spaceStorageDiskFlag selects the data disk on space.storage. Without it the
// request measures the system disk, as it always has.
const (
	spaceStorageDiskFlag = "disk"
	spaceStorageDataDisk = "data"
)

// dataStorageReport partitions the data disk: one row per account and agent
// whose native state is on it, the declarations, and the remainder. Shared
// inodes are counted once, for the first owner whose measurement finished.
// An unmeasured part is null with a reason; the remainder is then null too.
type dataStorageReport struct {
	MeasuredAt   time.Time         `json:"measured_at"`
	Data         *storageDisk      `json:"data"`
	Accounts     []dataStorageLeaf `json:"accounts"`
	Declarations *uint64           `json:"declarations"`
	Other        *uint64           `json:"other"`
	OtherReason  string            `json:"other_reason,omitempty"`
	Errors       []storageError    `json:"errors"`
}

// dataStorageLeaf is one account's native state for one agent, whichever
// boxes use it. Bytes is nil when it was not measured, never zero.
type dataStorageLeaf struct {
	Account string  `json:"account"`
	Agent   string  `json:"agent"`
	Bytes   *uint64 `json:"bytes"`
	Reason  string  `json:"reason,omitempty"`
}

func (l dataStorageLeaf) label() string { return "@" + l.Account + " / " + l.Agent }

const (
	dataDeclarationsLabel = "declarations"
	dataOtherLabel        = "other data and filesystem reserve"
)

// dataStorageView answers space.storage for the data disk inside the VM.
var dataStorageView = runDataStorageView

// parseSpaceStorageFlags accepts no flags (the system disk) or exactly
// --disk data.
func parseSpaceStorageFlags(flags map[string][]string) (data bool, err error) {
	switch {
	case len(flags) == 0:
		return false, nil
	case len(flags) == 1 && slices.Equal(flags[spaceStorageDiskFlag], []string{spaceStorageDataDisk}):
		return true, nil
	}
	return false, errors.New("invalid space storage selection")
}

func encodeDataStorage(out io.Writer, r *dataStorageReport) error {
	return json.NewEncoder(out).Encode(r)
}

// writeDataStorage prints the same rows as the JSON: every part ranked by
// size, unmeasured parts with their reason, then the measurement time.
func writeDataStorage(w io.Writer, space string, r *dataStorageReport, now time.Time) error {
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	_, _ = fmt.Fprintf(tw, "SPACE\t%s\n", space)
	if d := r.Data; d == nil || d.Total == 0 {
		_, _ = fmt.Fprintf(tw, "DATA DISK\tunavailable\t%s\n", "accounts & box settings (kept across VM rebuilds)")
	} else {
		mark := ""
		switch (spacetelemetry.Usage{Total: d.Total, Free: d.Free}).Pressure() {
		case spacetelemetry.DiskWarn:
			mark = "  ⚠ low"
		case spacetelemetry.DiskCritical:
			mark = "  ✖ almost full"
		}
		_, _ = fmt.Fprintf(tw, "DATA DISK\t%s of %s used, %s free (%.0f%%)%s\t%s\n", humanBytes(d.Used), humanBytes(d.Total), humanBytes(d.Free),
			100*float64(d.Used)/float64(d.Total), mark, "accounts & box settings (kept across VM rebuilds)")
	}
	_, _ = fmt.Fprintln(tw)
	_, _ = fmt.Fprintln(tw, "DATA DISK\tSIZE\tWHAT")
	type row struct {
		name, what string
		bytes      *uint64
	}
	var rows []row
	for _, l := range r.Accounts {
		what := "native account state"
		if l.Bytes == nil && l.Reason != "" {
			what = l.Reason
		}
		rows = append(rows, row{l.label(), what, l.Bytes})
	}
	rows = append(rows, row{dataDeclarationsLabel, "space, box and account settings", r.Declarations})
	otherWhat := "controller records, other files and the filesystem reserve"
	if r.Other == nil && r.OtherReason != "" {
		otherWhat = r.OtherReason
	}
	rows = append(rows, row{dataOtherLabel, otherWhat, r.Other})
	slices.SortStableFunc(rows, func(a, b row) int {
		switch {
		case a.bytes == nil && b.bytes != nil:
			return 1
		case a.bytes != nil && b.bytes == nil:
			return -1
		case a.bytes != nil && *a.bytes != *b.bytes:
			if *a.bytes > *b.bytes {
				return -1
			}
			return 1
		}
		return strings.Compare(a.name, b.name)
	})
	for _, rw := range rows {
		size := "unavailable"
		if rw.bytes != nil {
			size = humanBytes(*rw.bytes)
		}
		_, _ = fmt.Fprintf(tw, "  %s\t%s\t%s\n", rw.name, size, rw.what)
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	for _, e := range r.Errors {
		_, _ = fmt.Fprintf(w, "unavailable: %s: %s\n", e.Item, e.Reason)
	}
	_, err := fmt.Fprintf(w, "measured %s\n", timefmt.Clock(r.MeasuredAt.Local(), now, "15:04:05"))
	return err
}
