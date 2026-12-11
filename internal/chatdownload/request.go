package chatdownload

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/leogr/yoloctl/internal/chatimage"
)

type Read func(context.Context, string, chatimage.Frame, io.Writer) error

type Request struct {
	Frame chatimage.Frame
	Space string
	Dir   string
}

func NewRequest(space string, frame chatimage.Frame) (Request, error) {
	frame.V = chatimage.ProtocolVersion
	if err := frame.Validate(); err != nil {
		return Request{}, err
	}
	if frame.Bytes > chatimage.MaxArtifactBytes {
		return Request{}, errors.New("Chat saves files up to 4 MiB. Ask the sender to repost this file in parts of 4 MiB or less.") //nolint:staticcheck // shown to the person as written
	}
	dir, err := Directory()
	return Request{Space: space, Frame: frame, Dir: dir}, err
}

func (r Request) Prompt() string {
	f := r.Frame
	return fmt.Sprintf("Save %q (%s) posted by @%s in #%s to %s/? [y/N]",
		f.Name, size(f.Bytes), strings.TrimPrefix(f.Poster, "@"), strings.TrimPrefix(f.Channel, "#"), displayPath(r.Dir))
}

func (r Request) Save(ctx context.Context, read Read) (string, error) {
	f := r.Frame
	path, err := Save(ctx, r.Dir, f.Name, f.Bytes, f.SHA256, func(out io.Writer) error {
		return read(ctx, r.Space, f, out)
	})
	if err != nil {
		return "", fmt.Errorf("✗ %s was not saved: %w", f.Name, err)
	}
	return fmt.Sprintf("✓ Saved %s to %s", f.Name, displayPath(path)), nil
}

func displayPath(path string) string {
	if home, err := os.UserHomeDir(); err == nil && strings.HasPrefix(path, home+string(filepath.Separator)) {
		path = "~" + strings.TrimPrefix(path, home)
	}
	// Render a desktop directory with control characters as an escaped path.
	if strings.ContainsFunc(path, func(r rune) bool { return !unicode.IsPrint(r) }) {
		return fmt.Sprintf("%q", path)
	}
	return path
}

func size(n int64) string {
	const kib = 1 << 10
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GiB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
	case n >= kib:
		return fmt.Sprintf("%.1f KiB", float64(n)/kib)
	default:
		return fmt.Sprintf("%d B", n)
	}
}
