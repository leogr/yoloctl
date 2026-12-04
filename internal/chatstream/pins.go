package chatstream

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/leogr/yoloctl/internal/layout"
	"github.com/leogr/yoloctl/internal/managedchat"
)

const (
	PinsList   = "pins_list"
	PinsRead   = "pins_read"
	PinsState  = "pins_state"
	PinsAdd    = "pins_add"
	PinsRemove = "pins_remove"

	PinAccessDenied = "INVALID_TARGET"

	// AIRC counts the operation and channel toward IRC's 15 parameters.
	MaxPinStateIDs = 13
	MaxPinListRows = 500
	MaxPinSnippet  = 60
)

// PinQuery contains only the arguments of a typed pins action. Action carries
// its originating channel, local ID, and operation.
type PinQuery struct {
	Cursor string
	Limit  uint64
	MsgID  string
	MsgIDs []string
}

// PinMark describes an original message's pin status as of its history replay.
type PinMark struct {
	Revision uint64
	Pinned   bool
}

type pinSnapshot struct {
	Revision *uint64 `json:"revision"`
	Pinned   *bool   `json:"pinned"`
}

type PinItem struct {
	MsgID, Sender, Snippet string
	Time                   time.Time
}

type PinStatus struct {
	MsgID, State string
}

// PinEvent is one complete reply or an unsolicited change on the current
// stream. Event carries the channel, local action ID (for replies), and error.
type PinEvent struct {
	Kind          string
	Revision      uint64
	Next          string
	MsgID, Status string
	Items         []PinItem
	States        []PinStatus
}

type pinFrame struct {
	Kind      string  `json:"kind"`
	Channel   string  `json:"channel"`
	Revision  *uint64 `json:"revision"`
	Request   string  `json:"request"`
	Batch     string  `json:"batch"`
	Next      string  `json:"next"`
	Operation string  `json:"operation"`
	Code      string  `json:"code"`
	Sender    string  `json:"sender"`
	Time      string  `json:"time"`
	Snippet   string  `json:"snippet"`
}

type pendingPins struct {
	action       Action
	label, batch string
	until        time.Time
	reply        PinEvent
}

func pinID(s string) bool { return validReference(s, 128) && !strings.HasPrefix(s, ":") }

// PinStateRequestFits checks the released AIRC wire limits, including CRLF.
// The UI uses it to split its cached IDs into request-sized groups.
func PinStateRequestFits(channel string, ids []string) bool {
	if len(ids) == 0 || len(ids) > MaxPinStateIDs {
		return false
	}
	size := len("PINS STATE ") + len(channel) + len("\r\n")
	for _, id := range ids {
		if !pinID(id) {
			return false
		}
		size += 1 + len(id)
	}
	return size <= 512
}

func pinRequestFields(r Request) (string, bool) {
	switch r.Op {
	case PinsList, PinsRead:
		return " channel cursor limit", r.Limit > 0 && r.Limit <= MaxPinListRows &&
			(r.Cursor == "" || pinID(r.Cursor)) && r.MsgID == "" && len(r.MsgIDs) == 0
	case PinsState:
		return " channel msgids", PinStateRequestFits(r.Channel, r.MsgIDs) &&
			r.Cursor == "" && r.Limit == 0 && r.MsgID == ""
	case PinsAdd, PinsRemove:
		return " channel msgid", pinID(r.MsgID) && r.Cursor == "" && r.Limit == 0 && len(r.MsgIDs) == 0
	default:
		return "", false
	}
}

func (d *channelDriver) joinedForPins(name string) bool {
	ch := d.channels[name]
	return ch != nil && !ch.deleted && ch.membership == "joined"
}

func (d *channelDriver) canUsePins(a Action, alreadyQueued bool) bool {
	if a.Kind != PinsRead {
		return d.joinedForPins(a.Channel)
	}
	ch := d.channels[a.Channel]
	// A queued READ can finish before the self JOIN arrives.
	return ch != nil && !ch.deleted && !ch.archived &&
		(ch.membership == "joined" || ch.membership == "left" || alreadyQueued && ch.membership == "joining")
}

func (d *channelDriver) pinsAction(a Action) error {
	refuse := func(code, reason string) error {
		d.emit(Event{Kind: "pins", Channel: a.Channel, ID: a.ID, Action: a.Kind, State: "refused", Code: code,
			Pins: &PinEvent{Kind: "error"}, Err: errors.New(reason)})
		return nil
	}
	if !d.wire.channelPins || a.Kind == PinsRead && !d.wire.channelPinReads {
		return refuse("", "shared pins are unavailable on this connection")
	}
	if !d.canUsePins(a, false) || managedchat.ValidateChannelName(a.Channel) != nil {
		if a.Kind == PinsRead {
			return refuse(PinAccessDenied, "this channel's pins are unavailable on this connection")
		}
		return refuse("", "join the channel before using its pins")
	}
	if a.Pins == nil || !validReference(a.ID, 80) || a.Topic != nil || a.Reason != nil || a.Catalog != nil {
		return refuse("", "invalid managed pin action")
	}
	p := a.Pins
	r := Request{Op: a.Kind, Channel: a.Channel, Cursor: p.Cursor, Limit: p.Limit, MsgID: p.MsgID, MsgIDs: p.MsgIDs}
	if _, ok := pinRequestFields(r); !ok {
		return refuse("", "invalid managed pin request")
	}
	if d.pins != nil {
		return refuse("", "another pin request is pending")
	}
	// A broken exchange after writing may already have reached the server.
	until := d.partialTimeout
	if a.Kind == PinsAdd || a.Kind == PinsRemove {
		until = d.wire.replyTimeout
	}
	d.pins = &pendingPins{action: a, until: deadlineAfter(until)}
	reply, err := d.wire.exchange(r)
	if err != nil {
		return err
	}
	if !reply.OK {
		code, reason := "", "AIRC declined the pin request"
		if a.Kind == PinsRead && reply.Operation == a.Kind && reply.Channel == a.Channel && reply.Code == PinAccessDenied {
			code, reason = reply.Code, "this channel's pins are unavailable on this connection"
		}
		d.finishPins(PinEvent{Kind: "error"}, "refused", code, errors.New(reason))
		return nil
	}
	var queued struct {
		Status  string `json:"status"`
		Request string `json:"request"`
	}
	if json.Unmarshal(reply.Result, &queued) != nil || queued.Status != "queued" || layout.ValidateIdentity(queued.Request) != nil {
		d.cancelPins("", errors.New("AIRC did not correlate the pin request"))
		return nil
	}
	d.pins.label = queued.Request
	return nil
}

func (d *channelDriver) finishPins(event PinEvent, state, code string, err error) {
	p := d.pins
	d.pins = nil
	d.emit(Event{Kind: "pins", Channel: p.action.Channel, ID: p.action.ID, Action: p.action.Kind,
		State: state, Code: code, Err: err, Pins: &event})
}

func (d *channelDriver) cancelPins(channel string, err error) {
	p := d.pins
	if p == nil || channel != "" && p.action.Channel != channel {
		return
	}
	state := "refused"
	if p.action.Kind == PinsAdd || p.action.Kind == PinsRemove {
		state = "uncertain"
	}
	d.finishPins(PinEvent{Kind: "error"}, state, "", err)
}

func (d *channelDriver) pinRecord(r record) {
	if !d.wire.channelPins {
		return
	}
	if r.Kind == "update" || r.Kind == "invalidate" {
		if !d.joinedForPins(r.Channel) || r.Revision == nil {
			return
		}
		if r.Kind == "update" && (!pinID(r.MsgID) || !pinState(r.State, false)) {
			return
		}
		d.emit(Event{Kind: "pins", Channel: r.Channel,
			Pins: &PinEvent{Kind: r.Kind, Revision: *r.Revision, MsgID: r.MsgID, Status: r.State}})
		return
	}
	p := d.pins
	if p == nil || !d.canUsePins(p.action, true) {
		return
	}
	bad := func() { d.cancelPins("", errors.New("invalid or incomplete AIRC pin reply")) }
	switch r.Kind {
	case "list_start", "state_start", "ack", "error":
		if p.label == "" || r.Request != p.label || r.Channel != p.action.Channel {
			return
		}
		op := strings.TrimPrefix(p.action.Kind, "pins_")
		if r.Kind == "error" {
			if r.Operation == op {
				d.finishPins(PinEvent{Kind: "error"}, "refused", r.Code, fmt.Errorf("pin request refused: %s", r.Reason))
			}
			return
		}
		if r.Revision == nil {
			bad()
			return
		}
		if r.Kind == "ack" {
			if (op != "add" && op != "remove") || r.Operation != op || r.MsgID != p.action.Pins.MsgID {
				bad()
				return
			}
			status := "unpinned"
			if op == "add" {
				status = "pinned"
			}
			d.finishPins(PinEvent{Kind: "ack", Revision: *r.Revision, MsgID: r.MsgID, Status: status}, "confirmed", "", nil)
			return
		}
		if op == "read" {
			op = "list"
		}
		if r.Kind != op+"_start" || p.batch != "" || !validReference(r.Batch, 128) || r.Next != "" && !pinID(r.Next) {
			bad()
			return
		}
		p.batch = r.Batch
		p.reply = PinEvent{Kind: op, Revision: *r.Revision, Next: r.Next}
	case "item", "state", "end":
		if p.batch == "" || r.Batch != p.batch {
			return
		}
		if r.Kind == "end" {
			if p.action.Kind == PinsState && len(p.reply.States) != len(p.action.Pins.MsgIDs) {
				bad()
				return
			}
			d.finishPins(p.reply, "confirmed", "", nil)
			return
		}
		if r.Channel != p.action.Channel || !pinID(r.MsgID) || !p.addRow(r) {
			bad()
		}
	}
}

func (p *pendingPins) addRow(r record) bool {
	switch p.action.Kind {
	case PinsState:
		ids := p.action.Pins.MsgIDs
		i := len(p.reply.States)
		if r.Kind != "state" || i >= len(ids) || ids[i] != r.MsgID || !pinState(r.State, true) {
			return false
		}
		p.reply.States = append(p.reply.States, PinStatus{MsgID: r.MsgID, State: r.State})
	case PinsList, PinsRead:
		at, err := time.Parse(time.RFC3339Nano, r.Time)
		if r.Kind != "item" || uint64(len(p.reply.Items)) >= p.action.Pins.Limit || err != nil ||
			!validReference(r.Sender, 128) || utf8.RuneCountInString(r.Snippet) > MaxPinSnippet ||
			slices.ContainsFunc(p.reply.Items, func(item PinItem) bool { return item.MsgID == r.MsgID }) {
			return false
		}
		p.reply.Items = append(p.reply.Items, PinItem{MsgID: r.MsgID, Sender: r.Sender, Snippet: r.Snippet, Time: at})
	}
	return true
}

func pinState(state string, unavailable bool) bool {
	return state == "pinned" || state == "unpinned" || unavailable && state == "unavailable"
}
