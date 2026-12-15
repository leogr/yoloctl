package recipe

import (
	"errors"
	"fmt"
	"strings"
	"unicode"

	"github.com/leogr/yoloctl/internal/boxuse"
)

// CursorHint declares how a screen set draws an unaccepted completion.
type CursorHint struct {
	Prefix       Names            `yaml:"prefix"`
	CursorBorder string           `yaml:"cursor_border,omitempty"`
	Style        boxuse.CellStyle `yaml:"style"`
}

func (h *CursorHint) validate() error {
	if h == nil {
		return nil
	}
	//nolint:staticcheck // Keep the approved user-facing validation sentence.
	invalid := errors.New("Invalid cursor_hint. Supply the prompt prefix and a distinct suggestion style.")
	if len(h.Prefix) == 0 || h.Style == (boxuse.CellStyle{}) || !h.Style.Valid() {
		return invalid
	}
	for _, prefix := range h.Prefix {
		if strings.ContainsFunc(prefix, unicode.IsControl) {
			return invalid
		}
	}
	if h.CursorBorder != "" {
		if _, err := Pattern(h.CursorBorder, nil); err != nil {
			return fmt.Errorf("cursor_hint: %w", err)
		}
	}
	return nil
}

func (h *CursorHint) match(f Frame, row string, inputs map[string]string) (string, bool, error) {
	if h == nil || !f.Full || f.Holding || f.Truncated || !f.CursorVisible || f.StartRow != 0 || len(f.Lines) != f.Rows {
		return "", false, nil
	}
	suffix := f.CursorSuffixStyle
	if f.CursorRow < 0 || f.CursorRow >= f.Rows || suffix.Row != f.CursorRow ||
		suffix.Start != f.CursorCol || suffix.End >= f.Cols || suffix.PendingWrap || suffix.Style != h.Style {
		return "", false, nil
	}
	head, ok := suffix.Prefix(row)
	if !ok {
		return "", false, nil
	}
	var prefix string
	found := false
	for _, p := range h.Prefix {
		if !strings.HasPrefix(head, p) {
			continue
		}
		if found {
			return "", false, nil
		}
		prefix, found = p, true
	}
	if !found {
		return "", false, nil
	}
	if h.CursorBorder != "" {
		border, err := Pattern(h.CursorBorder, inputs)
		if err != nil || !cursorBorder(f, border) {
			return "", false, err
		}
	} else if f.CursorRow+1 >= f.Rows || f.Lines[f.CursorRow+1] != "" {
		// With no enclosing borders the next visible row must be empty.
		return "", false, nil
	}
	if head == prefix {
		head = strings.TrimRight(head, " ")
	}
	return head, true, nil
}
