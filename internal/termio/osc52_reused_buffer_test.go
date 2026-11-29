package termio

// The scanner with the caller's read buffer reused between writes, as a
// real reader does: every two-way split and small chunks of a set of streams
// read as the reference scanner does (from archyFable's review).

import (
	"bytes"
	"encoding/base64"
	"reflect"
	"strings"
	"testing"
)

func reusedBufferStreams() map[string][]byte {
	copy52 := "\x1b]52;c;" + base64.StdEncoding.EncodeToString([]byte(strings.Repeat("clip", 40))) + "\a"
	return map[string][]byte{
		"a title with accents, then text":      []byte("\x1b]0;caffè ✓ naïve\x1b\\plain text après"),
		"a copy, ST terminated":                []byte("before\x1b]52;c;aGVsbG8=\x1b\\after"),
		"a copy between two titles":            []byte("\x1b]2;one\a" + copy52 + "\x1b]2;two ✓\x1b\\tail"),
		"an ESC that ends nothing, then a BEL": []byte("\x1b]0;a\x1bb\x1bc\atext"),
		"raw 8-bit ST after UTF-8":             []byte("\x1b]0;✓✓✓\x9cafter ✓"),
		"an unfinished title":                  []byte("text \x1b]0;never ends ✓✓"),
		"two copies back to back":              []byte(copy52 + copy52 + "x"),
	}
}

func feedReusingBuffer(feed func([]byte) ([]byte, []OSC52), pieces [][]byte, reuse bool) ([]byte, []OSC52) {
	var out []byte
	var events []OSC52
	buf := make([]byte, 0, 4096)
	for _, p := range pieces {
		in := p
		if reuse {
			buf = append(buf[:0], p...) // the same read buffer every time
			in = buf
		}
		o, e := feed(in)
		out = append(out, o...) // copied before the buffer is reused
		events = append(events, e...)
	}
	return out, events
}

func TestOSC52ScannerWithAReusedReadBuffer(t *testing.T) {
	cases, splits := 0, 0
	for name, stream := range reusedBufferStreams() {
		check := func(kind string, pieces [][]byte) {
			var ref referenceScanner
			refOut, refEvents := feedReusingBuffer(ref.Feed, pieces, false)
			var s OSC52Scanner
			out, events := feedReusingBuffer(s.Feed, pieces, true)
			splits++
			if !bytes.Equal(out, refOut) || !reflect.DeepEqual(events, refEvents) {
				t.Fatalf("%s, %s: with a reused buffer the scanner differs from the reference:\n got %q %v\nwant %q %v", name, kind, out, events, refOut, refEvents)
			}
		}
		for i := 1; i < len(stream); i++ {
			check("split at "+string(rune('0'+i%10)), [][]byte{stream[:i], stream[i:]})
		}
		for _, size := range []int{1, 2, 3, 7, 64} {
			var pieces [][]byte
			for at := 0; at < len(stream); at += size {
				pieces = append(pieces, stream[at:min(at+size, len(stream))])
			}
			check("chunks", pieces)
		}
		cases++
	}
	t.Logf("RESULT %d streams, %d ways of cutting them (every two-way split, and chunks of 1, 2, 3, 7 and 64 bytes), the read buffer reused between writes: output and copy events equal the reference scanner's every time", cases, splits)
}
