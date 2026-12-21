package main

import (
	"context"

	tea "charm.land/bubbletea/v2"

	"github.com/leogr/yoloctl/internal/chatstream"
	"github.com/leogr/yoloctl/internal/chatui"
	"github.com/leogr/yoloctl/internal/filelink"
	"github.com/leogr/yoloctl/internal/followview"
)

// Standalone yoloctl follow owns its host terminal, so, as standalone chat,
// it is its own image host (chat_image_standalone.go): it reads the
// pictures its document links to inside its pinned navigation context and
// asks for no posted file.

// newFollowImages is the image host of a standalone Follow view whose links
// are pinned to nav, showing at most limit pictures.
func newFollowImages(ctx context.Context, nav filelink.Context, limit int) *standaloneImages {
	img := newStandaloneImages(ctx, "", nil)
	img.nav, img.limit = &nav, max(limit, 1)
	return img
}

// configureFollow installs Follow's picture callbacks, the program's send
// and the wrapper that sees every message first and filters every frame.
func (img *standaloneImages) configureFollow(opts *followview.Options) {
	opts.DiagramControl = standaloneDiagramControl
	opts.PreviewImage = func(r followview.PictureRequest) tea.Cmd {
		req := chatui.PreviewRequest{Request: r.Request, Generation: r.Generation, Path: r.Path, Target: r.Target, Chip: r.Caption, Cols: r.Cols, Rows: r.Rows}
		return func() tea.Msg { return standalonePreviewRequest(chatstream.Header{}, req) }
	}
	opts.ReleasePreview = func(token string) tea.Cmd {
		return func() tea.Msg { return standaloneReleaseMsg(token) }
	}
	opts.Relay = func(send func(tea.Msg)) { img.send = send }
	opts.Wrap = func(inner tea.Model) tea.Model {
		return &standaloneChat{inner: inner, img: img, translate: followPictureMsg}
	}
}

// followPictureMsg is the host's reply as Follow's own message.
func followPictureMsg(msg tea.Msg) tea.Msg {
	switch m := msg.(type) {
	case chatui.PreviewCapabilityMsg:
		return followview.PictureCapabilityMsg{Supported: m.Supported, Generation: m.Generation, MaxCols: m.MaxCols, MaxRows: m.MaxRows, Pixels: m.Pixels}
	case chatui.PreviewReadyMsg:
		return followview.PictureReadyMsg{Request: m.Request, Generation: m.Generation, Token: m.Token, ID: m.ID, Cols: m.Cols, Rows: m.Rows, Format: m.Format, Animated: m.Animated, Tile: m.Tile}
	case chatui.PreviewErrorMsg:
		return followview.PictureErrorMsg{Request: m.Request, Code: m.Code, Token: m.Token}
	}
	return msg
}
