package main

import (
	tea "charm.land/bubbletea/v2"

	"github.com/leogr/yoloctl/internal/chatimage"
	"github.com/leogr/yoloctl/internal/followview"
)

// followPictures is a Follow pane's end of the TUI's image control channel,
// as chatPreviews is a chat pane's: the host reads a linked picture inside
// this pane's registered navigation context and draws it; this end only
// asks, releases and relays replies.
type followPictures struct {
	conn *chatimage.Conn
}

// claimFollowPictures takes the inherited image channel, if the TUI gave
// one. Without it the pane shows captions only.
func claimFollowPictures() *followPictures {
	f, err := chatimage.InheritedChannel()
	if err != nil || f == nil {
		return &followPictures{}
	}
	return &followPictures{conn: chatimage.NewConn(f, false)}
}

func (c *followPictures) close() {
	if c.conn != nil {
		_ = c.conn.Close()
	}
}

// configure installs the picture callbacks and the relay of host frames.
func (c *followPictures) configure(opts *followview.Options) {
	if c.conn == nil {
		return
	}
	conn := c.conn
	opts.DiagramControl = func(f chatimage.Frame) tea.Cmd {
		return func() tea.Msg {
			if err := conn.Send(f); err != nil {
				return followview.PictureErrorMsg{Request: f.Request, Code: "unavailable"}
			}
			return nil
		}
	}
	opts.PreviewImage = func(r followview.PictureRequest) tea.Cmd {
		return func() tea.Msg {
			f := chatimage.Frame{Op: chatimage.OpPreview, Generation: r.Generation, Request: r.Request, Source: chatimage.SourceFile,
				Path: r.Path, FileRoot: pictureRoot(r.Target), FileOrigin: r.Target.Origin, Chip: r.Caption, MaxCols: r.Cols, MaxRows: r.Rows}
			if err := conn.Send(f); err != nil {
				return followview.PictureErrorMsg{Request: r.Request, Code: "unavailable"}
			}
			return nil
		}
	}
	opts.ReleasePreview = func(token string) tea.Cmd {
		return func() tea.Msg {
			_ = conn.Send(chatimage.Frame{Op: chatimage.OpRelease, Token: token})
			return nil
		}
	}
	opts.Relay = func(send func(tea.Msg)) {
		go func() {
			// When the channel ends, pictures are unsupported for this pane.
			defer send(followview.PictureCapabilityMsg{})
			for {
				f, err := conn.Receive()
				if err != nil {
					return
				}
				if msg := followFrameMsg(f); msg != nil {
					send(msg)
				}
			}
		}()
	}
}

// followFrameMsg is a host frame as Follow's own message, or nil.
func followFrameMsg(f chatimage.Frame) tea.Msg {
	switch f.Op {
	case chatimage.OpCapability:
		return followview.PictureCapabilityMsg{Supported: f.Supported, Generation: f.Generation, MaxCols: f.MaxCols, MaxRows: f.MaxRows, Pixels: f.Pixels}
	case chatimage.OpReady:
		return followview.PictureReadyMsg{Request: f.Request, Generation: f.Generation, Token: f.Token, ID: f.ID, Cols: f.Cols, Rows: f.Rows, Format: f.Format, Animated: f.Animated, Tile: f.Tile}
	case chatimage.OpError:
		return followview.PictureErrorMsg{Request: f.Request, Code: f.Code, Token: f.Token}
	}
	return nil
}
