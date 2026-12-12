package chatstream

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/leogr/yoloctl/internal/managedchat"
)

// SystemFeature is the AIRC client feature that reads typed SYSTEM records
// (`--system-messages` on a JSONL v2 stream).
const SystemFeature = "system-messages"

// SystemLocalFeature is the AIRC feature that reports each SYSTEM record's
// origin: `local` when the room server's private control socket posted it.
const SystemLocalFeature = "system-local"

// systemSingleDeliveryFeature advertises support for one live SYSTEM event
// with a list of destinations. The ready frame records actual negotiation.
const systemSingleDeliveryFeature = "system-single-delivery"

// ActivitySource is the source name yoloctl's controller posts its activity
// records under through the room server's private socket, and ActivityKind
// their kind. AIRC stamps the source as the record's publisher.
const (
	ActivitySource = "yoloctl"
	ActivityKind   = "yoloctl.activity"
)

// AIRC's SYSTEM envelope bounds (AIRC src/system.rs).
const (
	maxSystemKind  = 64
	maxSystemText  = 300
	maxSystemData  = 1024
	maxSystemDepth = 8
)

// SystemRecord is a typed AIRC SYSTEM record, checked against AIRC's own
// envelope rules. It carries no authority: the chat view trusts it as
// yoloctl activity only after its own check of Origin, Publisher and Kind.
type SystemRecord struct {
	Kind, Severity string
	// Publisher is the server's stamp: an account, or a local source name.
	Publisher string
	// Origin is "local" or "account" when the stream's client reports it
	// (Header.SystemLocal); empty when it cannot, so nothing is local.
	Origin string
	// Data is the record's JSON object, or nil.
	Data json.RawMessage
}

// systemMessage checks one typed `system` event and returns it as a message
// with no sender. Any value outside AIRC's envelope is a frame error.
func systemMessage(r record, h Header) (Message, error) {
	bad := func(what string) (Message, error) {
		return Message{}, errors.New("AIRC sent a SYSTEM record with an invalid " + what)
	}
	if r.Version != 1 {
		return bad("version")
	}
	if !validSystemKind(r.Kind) {
		return bad("kind")
	}
	if r.Severity != "info" && r.Severity != "warning" && r.Severity != "error" {
		return bad("severity")
	}
	if !validSystemText(r.Text) {
		return bad("text")
	}
	if managedchat.ValidateChannelName(r.Channel) != nil {
		return bad("channel")
	}
	if !validReference(r.MsgID, 128) {
		return bad("message ID")
	}
	at, err := time.Parse(time.RFC3339Nano, r.Time)
	if err != nil {
		return bad("time")
	}
	if !validSystemPublisher(r.Publisher) {
		return bad("publisher")
	}
	s := &SystemRecord{Kind: r.Kind, Severity: r.Severity, Publisher: r.Publisher}
	if len(r.Data) > 0 {
		var compact bytes.Buffer
		if json.Compact(&compact, r.Data) != nil || compact.Len() > maxSystemData || !systemObject(compact.Bytes()) {
			return bad("data")
		}
		s.Data = json.RawMessage(compact.Bytes())
	}
	if h.SystemLocal {
		if r.Origin == nil || (*r.Origin != "local" && *r.Origin != "account") {
			return bad("origin")
		}
		s.Origin = *r.Origin
	}
	return Message{Channel: r.Channel, ID: r.MsgID, Text: r.Text, Time: at, System: s}, nil
}

// validSystemKind: dot-separated lowercase ASCII segments that start with a
// letter and hold letters, digits or hyphens, 64 bytes at most.
func validSystemKind(kind string) bool {
	if len(kind) > maxSystemKind || !strings.Contains(kind, ".") {
		return false
	}
	for _, segment := range strings.Split(kind, ".") {
		if segment == "" || segment[0] < 'a' || segment[0] > 'z' {
			return false
		}
		for i := 0; i < len(segment); i++ {
			if c := segment[i]; (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' {
				return false
			}
		}
	}
	return true
}

// validSystemText: one nonblank line of at most 300 UTF-8 bytes with no
// controls or Unicode line and paragraph separators.
func validSystemText(text string) bool {
	return len(text) <= maxSystemText && utf8.ValidString(text) && strings.TrimSpace(text) != "" &&
		!strings.ContainsFunc(text, func(r rune) bool { return unicode.IsControl(r) || r == '\u2028' || r == '\u2029' })
}

// validSystemPublisher: a canonical IRC name, as AIRC stamps it: a valid
// nick equal to its own case fold, so no uppercase, `[`, `]`, `\` or `^`.
func validSystemPublisher(name string) bool {
	if name == "" || len(name) > 24 {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if (c < 'a' || c > 'z') && strings.IndexByte("{}|`_", c) < 0 && (i == 0 || (c < '0' || c > '9') && c != '-') {
			return false
		}
	}
	return true
}

// systemObject: a JSON object with at most eight nested containers.
func systemObject(data []byte) bool {
	if len(data) == 0 || data[0] != '{' {
		return false
	}
	depth, inString, escaped := 0, false, false
	for _, c := range data {
		switch {
		case inString && escaped:
			escaped = false
		case inString && c == '\\':
			escaped = true
		case c == '"':
			inString = !inString
		case inString:
		case c == '{' || c == '[':
			if depth++; depth > maxSystemDepth {
				return false
			}
		case c == '}' || c == ']':
			depth--
		}
	}
	return true
}

// decodeSystemRecord validates the whole envelope and route before any
// destination receives a message.
func decodeSystemRecord(r record, h Header, routed bool) (Message, []string, error) {
	m, err := systemMessage(r, h)
	if err != nil {
		return Message{}, nil, err
	}
	if !routed && len(r.Channels) == 0 {
		return m, []string{m.Channel}, nil
	}
	bad := errors.New("AIRC sent a SYSTEM record with invalid channel routing")
	var names []string
	if json.Unmarshal(r.Channels, &names) != nil || len(names) == 0 || names[0] != m.Channel {
		return Message{}, nil, bad
	}
	if (!routed || r.Batch != "") && len(names) != 1 {
		return Message{}, nil, bad
	}
	for i := 1; i < len(names); i++ {
		if names[i] <= names[i-1] || managedchat.ValidateChannelName(names[i]) != nil {
			return Message{}, nil, bad
		}
	}
	return m, names, nil
}

func (d *driver) systemRecord(r record) error {
	m, names, err := decodeSystemRecord(r, d.header, d.systemChannels)
	if err != nil {
		return err
	}
	if !slices.Contains(names, d.header.Channel) {
		if r.Batch != "" && d.batches[r.Batch] != nil {
			return errors.New("history child escaped its channel/batch")
		}
		return nil
	}
	d.emitSystemMessage(m, r.Batch)
	return nil
}

// emitSystemMessage applies the channel's history bookkeeping to a decoded
// message. A projection never decodes or expands its wire route again.
func (d *driver) emitSystemMessage(m Message, batchID string) {
	batch := d.batches[batchID]
	if d.historyLost && batchID != "" && batch == nil {
		return
	}
	if batch != nil && (batch.discard || batch.older && batch.gapped) {
		return
	}
	m.Channel = d.header.Channel
	m.Replay, m.Older = batch != nil, batch != nil && batch.older
	if batch != nil {
		batch.messages++
	}
	d.emit(Event{Kind: "message", Message: m, historyBatch: batchID})
}

// systemRecord routes one typed SYSTEM record to its channel, with the
// checks a room message gets: a history page's record stays in the page's
// channel and within the page's bound.
func (d *channelDriver) systemRecord(r record) error {
	channel := d.channels[r.Channel]
	if r.Batch != "" {
		owner := d.batchOwner[r.Batch]
		if owner == "" && d.historyLost {
			return nil
		}
		if owner != r.Channel || channel == nil {
			return errors.New("history child escaped its channel/batch")
		}
	}
	m, names, err := decodeSystemRecord(r, d.wire.header, d.wire.systemChannels)
	if err != nil {
		return err
	}
	if r.Batch == "" {
		// The AIRC client verifies JOINs. Local membership can be unknown
		// after a gap, so deliver to each known adapter as for scalar events.
		for _, name := range names {
			if destination := d.channels[name]; destination != nil {
				destination.adapter.emitSystemMessage(m, "")
			}
		}
		return nil
	}
	channel.adapter.emitSystemMessage(m, r.Batch)
	if batch := channel.adapter.batches[r.Batch]; batch != nil && !batch.discard && d.history != nil && d.history.batch == r.Batch {
		if uint64(batch.messages) > d.history.wireRequest().Limit {
			return errors.New("AIRC history exceeded its requested page bound")
		}
	}
	return nil
}
