package main

import (
	"context"
	"errors"

	"github.com/leogr/yoloctl/internal/filelink"
	"github.com/leogr/yoloctl/internal/followview"
	"github.com/leogr/yoloctl/internal/tui"
)

func init() { tui.ReadLinkedImage = readLinkedImage }

// readLinkedImage reads a picture a document links to, inside the pane's
// registered navigation context: on the host through the bounded no-follow
// open, in a space through the VM reader, which checks the running space's
// grants and the navigation root again for this read.
func readLinkedImage(ctx context.Context, c filelink.Context, path string) ([]byte, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	if !c.Accept(filelink.Target{Mode: c.Mode, Space: c.Space, Root: c.Root, Path: path}) {
		return nil, errors.New("the picture is outside its navigation root")
	}
	if c.Mode == "host" {
		return followview.HostReader{Root: c.Root}.ReadImage(ctx, path)
	}
	r := followVMReader(c.Space, path)
	r.Root = c.Root
	return r.ReadImage(ctx, path)
}

func pictureRoot(t filelink.Target) string {
	if t.Origin == "" {
		return ""
	}
	return t.Root
}
