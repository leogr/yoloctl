package spaceview

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/leogr/yoloctl/internal/timefmt"
)

// dataStorageReport mirrors `yoloctl space storage SPACE --disk data --json`.
type dataStorageReport struct {
	MeasuredAt time.Time `json:"measured_at"`
	Data       *struct {
		Used uint64 `json:"used"`
	} `json:"data"`
	Accounts []struct {
		Account string  `json:"account"`
		Agent   string  `json:"agent"`
		Bytes   *uint64 `json:"bytes"`
		Reason  string  `json:"reason"`
	} `json:"accounts"`
	Declarations *uint64 `json:"declarations"`
	Other        *uint64 `json:"other"`
	OtherReason  string  `json:"other_reason"`
	Errors       []struct {
		Item   string `json:"item"`
		Reason string `json:"reason"`
	} `json:"errors"`
}

func decodeDataStorage(raw []byte) (*dataStorageReport, error) {
	var r dataStorageReport
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, err
	}
	return &r, nil
}

// dataUsageBarWidth is the size bar beside each row once the popup is wide
// enough to keep it beside the owner's name.
const (
	dataUsageBarCells = 10
	dataUsageBarWidth = 60
)

// dataFillLines is the popup's "What fills it": measuring, its error, or the
// owners of the data disk ranked by allocated size.
func (m *Model) dataFillLines(p *popup, r *dataStorageReport, width int) []line {
	t := m.theme
	switch {
	case p.loading:
		frames := []string{"◐", "◓", "◑", "◒"}
		return []line{{txt(frames[m.pulse%4]+" measuring what fills it…", t.Dim)}}
	case p.err != "":
		out := []line{{txt("What fills it", t.Label).bold()}}
		return appendDiskText(out, seg{}, txt("unavailable: "+p.err, t.Bad), width)
	case r == nil:
		return nil
	}
	type row struct {
		label  line // one segment per colored part
		plain  string
		note   string
		bytes  *uint64
		reason string
	}
	var rows []row
	for _, a := range r.Accounts {
		rows = append(rows, row{
			label: line{txt("@"+a.Account, t.Account).bold(), txt(" / ", t.Dim), txt(a.Agent, t.agent(a.Agent))},
			plain: "@" + a.Account + " / " + a.Agent, bytes: a.Bytes, reason: a.Reason})
	}
	rows = append(rows, row{label: line{txt("declarations", t.Label).bold()}, plain: "declarations",
		note: "space, box and account settings", bytes: r.Declarations})
	rows = append(rows, row{label: line{txt("other data and filesystem reserve", t.Label).bold()},
		plain: "other data and filesystem reserve", bytes: r.Other, reason: r.OtherReason})
	// Largest first, then what was not measured; ties use the displayed name.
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
		return strings.Compare(a.plain, b.plain)
	})
	var used uint64
	if r.Data != nil {
		used = r.Data.Used
	}
	heading := line{txt("What fills it", t.Label).bold()}
	measured := "measured " + timefmt.Clock(r.MeasuredAt.Local(), m.now, "15:04:05")
	out := []line{heading}
	if heading.width()+2+textWidth(measured) <= width {
		out[0] = append(heading, txt("  "+measured, t.Dim))
	} else {
		out = appendDiskText(out, seg{}, txt(measured, t.Dim), width)
	}
	for _, rw := range rows {
		// The size column stays first; an unmeasured row shows a dash there
		// and its reason beneath the owner.
		size := txt(fmt.Sprintf("  %8s  ", "—"), t.Dim)
		if rw.bytes != nil {
			size = txt(fmt.Sprintf("  %8s  ", binaryBytes(*rw.bytes)), t.Text)
		}
		single := line{size}
		if width >= dataUsageBarWidth {
			cells := 0
			if rw.bytes != nil && used > 0 {
				cells = min(int(float64(*rw.bytes)/float64(used)*dataUsageBarCells+0.5), dataUsageBarCells)
			}
			single = append(single, txt(fmt.Sprintf("%-*s ", dataUsageBarCells, strings.Repeat("▪", cells)), t.Brand))
		}
		single = append(single, rw.label...)
		if rw.bytes != nil && rw.note != "" && single.width()+2+textWidth(rw.note) <= width {
			single = append(single, txt("  "+rw.note, t.Dim))
		}
		if single.width() <= width {
			out = append(out, single)
		} else {
			// Narrow: the owner wraps beneath its size.
			out = appendDiskText(out, size, seg{text: rw.plain, style: rw.label[0].style}, width)
		}
		if rw.bytes == nil {
			reason := "unavailable"
			if rw.reason != "" {
				reason += ": " + rw.reason
			}
			out = appendDiskText(out, txt(strings.Repeat(" ", textWidth(size.text)), t.Dim), txt(reason, t.Dim), width)
		}
	}
	for _, e := range r.Errors {
		out = appendDiskText(out, txt("  ", t.Bad), txt("unavailable: "+e.Item+": "+e.Reason, t.Bad), width)
	}
	return out
}

// binaryBytes spells out the binary unit (4.3 GiB, 922 MiB, 0 B), so a size
// never reads as a plan's percentage.
func binaryBytes(v uint64) string {
	units := []string{"B", "KiB", "MiB", "GiB", "TiB"}
	f, i := float64(v), 0
	for f >= 1024 && i < len(units)-1 {
		f /= 1024
		i++
	}
	if i == 0 || f >= 10 {
		return fmt.Sprintf("%.0f %s", f, units[i])
	}
	return oneDecimal(f) + " " + units[i]
}
