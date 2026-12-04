package chatimage

import (
	"slices"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi/kitty"
)

// Placement is one displayed preview: its 24-bit image ID and its size in
// cells. Placeholder cells are valid only inside it.
type Placement struct {
	ID         uint32
	Rows, Cols int
	Token      string // host-issued; the child releases by it
	Order      uint64 // assigned when first placed and retained on refit
	Request    uint64
	Generation uint64
	SourceHash string // set for a Mermaid diagram
}

// PlacePreview adds a placement to the owner's oldest-first list. When the
// list is full its oldest placement gives way. A refit keeps its place in
// the order even though it gets a new image ID and token.
func PlacePreview(list []Placement, p Placement, limit int) (kept, evicted []Placement) {
	n := max(len(list)-max(limit, 1)+1, 0)
	evicted = slices.Clone(list[:n])
	kept = slices.Clone(list[n:])
	at := slices.IndexFunc(kept, func(other Placement) bool { return p.Order != 0 && other.Order > p.Order })
	if at < 0 {
		at = len(kept)
	}
	return slices.Insert(kept, at, p), evicted
}

// Registry records, per owning session, the previews it may display, oldest
// first. The owner is the host's session value (compared by identity), so a
// replaced or reopened session never inherits an earlier registration. IDs
// route cells to images; they are not secrets.
type Registry struct {
	mu     sync.Mutex
	active map[any][]Placement
	ledger *Ledger
}

// NewRegistry returns an empty registry that records chips in ledger.
func NewRegistry(ledger *Ledger) *Registry {
	return &Registry{active: map[any][]Placement{}, ledger: ledger}
}

// Activate adds p to the owner's displayed previews and records its chip for
// copy. With limit already displayed, the oldest go first: it returns them,
// and the caller deletes their images.
func (r *Registry) Activate(owner any, p Placement, chip string, limit int) (evicted []Placement, ok bool) {
	if r == nil || owner == nil || p.ID == 0 || p.ID > 0xffffff || p.Rows < 1 || p.Cols < 1 {
		return nil, false
	}
	r.mu.Lock()
	r.active[owner], evicted = PlacePreview(r.active[owner], p, limit)
	r.mu.Unlock()
	r.ledger.Remember(p.ID, chip)
	return evicted, true
}

// ReleaseToken forgets the owner's preview that token names, so a stale
// release cannot remove another or a newer preview.
func (r *Registry) ReleaseToken(owner any, token string) (Placement, bool) {
	if r == nil || token == "" {
		return Placement{}, false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	list := r.active[owner]
	for i, p := range list {
		if p.Token == token {
			r.active[owner] = append(append([]Placement(nil), list[:i]...), list[i+1:]...)
			if len(r.active[owner]) == 0 {
				delete(r.active, owner)
			}
			return p, true
		}
	}
	return Placement{}, false
}

// Release forgets every preview of the owner (close, access loss) and
// returns them.
func (r *Registry) Release(owner any) []Placement {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	list := r.active[owner]
	delete(r.active, owner)
	return list
}

// All returns every registered preview, for freeing them when the host exits.
func (r *Registry) All() []Placement {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []Placement
	for _, list := range r.active {
		out = append(out, list...)
	}
	return out
}

// Active returns the owner's displayed previews, oldest first.
func (r *Registry) Active(owner any) []Placement {
	if r == nil || owner == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]Placement(nil), r.active[owner]...)
}

// inert replaces a placeholder cell that may not be shown: same width, no
// image.
const inert = " "

// diacriticIndex maps each Kitty row/column diacritic to its number.
// kitty.Diacritic returns the first entry for any out-of-range index, so the
// table ends where that entry repeats.
var diacriticIndex = func() map[rune]int {
	first := kitty.Diacritic(0)
	m := map[rune]int{first: 0}
	for i := 1; i < 4096; i++ { // the protocol defines a few hundred
		r := kitty.Diacritic(i)
		if r == first {
			break
		}
		m[r] = i
	}
	return m
}()

// FilterLine neutralizes every Kitty placeholder cell in one rendered row that
// is not a complete cell of one of ps: exactly a row and a column mark inside
// that placement's size, drawn in its 24-bit ID colour. With no placements
// (the session displays no preview) every placeholder cell is neutralized.
// Escape sequences and other text are kept byte for byte. A row whose cells
// are all kept is returned as it is; others are copied once.
func FilterLine(line string, ps []Placement) string {
	if !strings.ContainsRune(line, Placeholder) {
		return line
	}
	// out stays empty while every cell is kept: the row is returned as it is.
	var out strings.Builder
	copied := 0 // line[:copied] is in out
	var fg uint32
	for i := 0; i < len(line); {
		if line[i] == 0x1b {
			n, next := escapeLen(line[i:], fg)
			fg = next
			i += n
			continue
		}
		r, size := utf8.DecodeRuneInString(line[i:])
		if r != Placeholder {
			i += size
			continue
		}
		j := i + size
		var marks [2]int
		n := 0
		valid := true
		for j < len(line) {
			m, msize := utf8.DecodeRuneInString(line[j:])
			if !unicode.Is(unicode.Mn, m) {
				break
			}
			idx, known := diacriticIndex[m]
			if !known {
				valid = false
			}
			if n < len(marks) {
				marks[n] = idx
			}
			n++
			j += msize
		}
		if !valid || n != 2 || !inside(ps, fg, marks[0], marks[1]) {
			if copied == 0 && out.Len() == 0 {
				out.Grow(len(line))
			}
			out.WriteString(line[copied:i])
			out.WriteString(inert)
			copied = j
		}
		i = j
	}
	if out.Len() == 0 {
		return line
	}
	out.WriteString(line[copied:])
	return out.String()
}

// inside reports a cell (row, col) of the placement whose ID is fg.
func inside(ps []Placement, fg uint32, row, col int) bool {
	for _, p := range ps {
		if fg == p.ID {
			return row < p.Rows && col < p.Cols
		}
	}
	return false
}

// escapeLen is the length of a well-formed escape sequence at the start of s
// and the 24-bit foreground after it (only SGR changes it). It is strict, so
// malformed input cannot hide cells: a CSI is parameter and intermediate bytes
// (0x20–0x3f) and one final byte (0x40–0x7e), and ends before any other byte;
// an OSC must end with BEL or ST, else only its introducer is consumed; ESC
// with a byte outside 0x20–0x7e is consumed alone.
func escapeLen(s string, fg uint32) (int, uint32) {
	if len(s) < 2 {
		return len(s), fg
	}
	switch s[1] {
	case '[':
		for k := 2; k < len(s); k++ {
			switch c := s[k]; {
			case c >= 0x20 && c <= 0x3f:
				continue
			case c >= 0x40 && c <= 0x7e:
				if c == 'm' {
					if _, next, ok := parseSGR(s[:k+1], fg); ok {
						fg = next
					}
				}
				return k + 1, fg
			default:
				return k, fg
			}
		}
		return len(s), fg
	case ']':
		for k := 2; k < len(s); k++ {
			if s[k] == 0x07 {
				return k + 1, fg
			}
			if s[k] == 0x1b {
				if k+1 < len(s) && s[k+1] == '\\' {
					return k + 2, fg
				}
				break
			}
		}
		return 2, fg
	}
	if s[1] >= 0x20 && s[1] <= 0x7e {
		return 2, fg
	}
	return 1, fg
}

// NeutralizeText replaces every Kitty placeholder cell (U+10EEEE and its
// combining marks) in plain chrome text, such as a workload-set title or a
// link shown in a prompt, with one space. Such text never displays a preview.
func NeutralizeText(s string) string {
	if !strings.ContainsRune(s, Placeholder) {
		return s
	}
	var out strings.Builder
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if r != Placeholder {
			out.WriteString(s[i : i+size])
			i += size
			continue
		}
		i += size
		for i < len(s) {
			m, msize := utf8.DecodeRuneInString(s[i:])
			if !unicode.Is(unicode.Mn, m) {
				break
			}
			i += msize
		}
		out.WriteString(inert)
	}
	return out.String()
}

// ReplaceDiagram changes only the tile named by its host-issued token and
// source identity. The replacement keeps its slot in the eviction order.
func ReplaceDiagram(list []Placement, token, sourceHash string, next Placement) ([]Placement, Placement, bool) {
	for i, old := range list {
		if old.Token == token && old.SourceHash != "" && old.SourceHash == sourceHash {
			next.Order, next.Token, next.SourceHash = old.Order, old.Token, old.SourceHash
			out := slices.Clone(list)
			out[i] = next
			return out, old, true
		}
	}
	return list, Placement{}, false
}

func (r *Registry) ReplaceDiagram(owner any, token, sourceHash string, next Placement, chip string) (Placement, bool) {
	r.mu.Lock()
	list, old, ok := ReplaceDiagram(r.active[owner], token, sourceHash, next)
	if ok {
		r.active[owner] = list
	}
	r.mu.Unlock()
	if ok {
		r.ledger.Remember(next.ID, chip)
	}
	return old, ok
}
