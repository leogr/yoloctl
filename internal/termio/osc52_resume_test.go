package termio

import (
	"bytes"
	"math/rand"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"
)

// referenceScanner is the scanner before it resumed a pending OSC's search
// (it copied and rescanned the whole pending sequence on every write).
type referenceScanner struct{ pending []byte }

func (s *referenceScanner) Feed(p []byte) (output []byte, events []OSC52) {
	// With nothing pending, read p in place: output, events and the carried
	// suffix below are all copied out of input.
	input := p
	if len(s.pending) > 0 {
		input = append(s.pending, p...)
	}
	s.pending = nil

	for len(input) > 0 {
		start, introLen, incompleteAt := findOSC(input)
		if start < 0 {
			// Retain only the suffix whose meaning depends on the next write:
			// either ESC (possibly the first half of ESC ]) or an incomplete
			// UTF-8 rune (whose continuation bytes may equal raw C1 controls).
			if incompleteAt >= 0 {
				output = append(output, input[:incompleteAt]...)
				s.pending = append(s.pending, input[incompleteAt:]...)
			} else {
				output = append(output, input...)
			}
			break
		}
		output = append(output, input[:start]...)
		input = input[start:]

		end, termLen := referenceTerminator(input, introLen)
		if end < 0 {
			if len(input) > maxBufferedOSCBytes {
				// Do not retain attacker-controlled output without a bound.
				// Passing an overlong, incomplete sequence to the emulator is
				// safe: it is not forwarded to the host clipboard.
				output = append(output, input...)
			} else {
				s.pending = append(s.pending, input...)
			}
			break
		}

		raw := input[:end+termLen]
		if event, ok := parseOSC52(raw, introLen, end); ok {
			events = append(events, event)
		} else {
			output = append(output, raw...)
		}
		input = input[end+termLen:]
	}
	return output, events
}

func referenceTerminator(p []byte, start int) (int, int) {
	for i := start; i < len(p); {
		b := p[i]
		if b < utf8.RuneSelf {
			switch {
			case b == '\a':
				return i, 1
			case b == '\x1b' && i+1 < len(p) && p[i+1] == '\\':
				return i, 2
			}
			i++
			continue
		}

		// OSC strings may contain UTF-8 (for example a window title). Skip
		// valid runes so a 9C continuation byte is not mistaken for raw C1 ST.
		if utf8.RuneStart(b) && utf8.FullRune(p[i:]) {
			if _, size := utf8.DecodeRune(p[i:]); size > 1 {
				i += size
				continue
			}
		}
		if b == '\x9c' { // standalone 8-bit ST
			return i, 1
		}
		i++
	}
	return -1, 0
}

// The resumed search reads every stream exactly as the full rescan did, for
// every split of it into writes: the same output and events per write and
// the same pending bytes after each.
func TestOSC52ScannerResumeMatchesFullRescan(t *testing.T) {
	pieces := []string{
		"plain ", "\x1b]52;c;aGVsbG8=\x07", "\x1b]52;c;", "aGVs", "bG8=", "\x1b\\", "\x1b", "\\", "\x9d", "\x9c",
		"\x1b]0;title ❯ ok\x07", "❯", "\xe2", "\x9d", "\xaf", "\xe2\x9c", "\x9d", "\x1b[31m", "\x07", "é", "\xff",
		"\x1b]52;c;?\x1b\\", "\x1b]52;", "x;", "\x1b]8;;https://example.org\x1b\\", "\r\n",
	}
	r := rand.New(rand.NewSource(1))
	for round := 0; round < 3000; round++ {
		var stream strings.Builder
		for n := 1 + r.Intn(14); n > 0; n-- {
			stream.WriteString(pieces[r.Intn(len(pieces))])
		}
		data := []byte(stream.String())
		var got OSC52Scanner
		var want referenceScanner
		for len(data) > 0 {
			n := 1 + r.Intn(min(len(data), 1+r.Intn(8)))
			chunk := append([]byte(nil), data[:n]...)
			data = data[n:]
			gotOut, gotEvents := got.Feed(append([]byte(nil), chunk...))
			wantOut, wantEvents := want.Feed(append([]byte(nil), chunk...))
			if !bytes.Equal(gotOut, wantOut) || !reflect.DeepEqual(gotEvents, wantEvents) || !bytes.Equal(got.Pending(), want.pending) {
				t.Fatalf("round %d, write %q of %q: output %q events %v pending %q; reference %q %v %q",
					round, chunk, stream.String(), gotOut, gotEvents, got.Pending(), wantOut, wantEvents, want.pending)
			}
		}
	}
}

// A large copy sent in small writes is scanned once: feeding 1 MiB of
// payload 64 bytes at a time costs about what one write of it does.
func BenchmarkOSC52PayloadInSmallWrites(b *testing.B) {
	payload := bytes.Repeat([]byte("QUJD"), 1<<18)
	for i := 0; i < b.N; i++ {
		var s OSC52Scanner
		s.Feed([]byte("\x1b]52;c;"))
		for p := payload; len(p) > 0; p = p[min(64, len(p)):] {
			s.Feed(p[:min(64, len(p))])
		}
		if _, events := s.Feed([]byte("\x07")); len(events) != 1 {
			b.Fatal("no event")
		}
	}
}
