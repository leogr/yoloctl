package mermaid

import (
	"bufio"
	"bytes"
	"context"
	"image"
	"image/png"
	"io"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/chatimage"
)

func TestGraphicalWorkerFitsZoomsAndPans(t *testing.T) {
	c, starts, _ := testClient(t, func() *exec.Cmd {
		cmd := exec.Command(os.Args[0], WorkerArgument)
		cmd.Env = []string{"LANG=C.UTF-8"}
		return cmd
	})
	for _, source := range []string{
		"flowchart LR\n A[Compile] --> B[Verify] --> C[Deliver]",
		"flowchart LR\n subgraph Stage\n A[Read] --> B[Compare]\n end\n B --> C[Decide]\n C --> A",
		"sequenceDiagram\n participant A as José\n participant B as Zoë\n A->>B: Déjà vu\n Note over A,B: Ω review\n B-->>A: ✓",
	} {
		frame := func(view chatimage.DiagramView) chatimage.Frame {
			return chatimage.DiagramFrame(1, 1, 80, 24, "", source, view)
		}
		fit, err := c.PrepareDiagram(t.Context(), frame(chatimage.DiagramView{}), 8, 16)
		if err != nil || fit.Tile == nil || fit.Tile.Width != 640 || fit.Tile.Height != 384 {
			t.Fatalf("fit tile: %+v, %v", fit.Tile, err)
		}
		view := fit.Tile.View
		view.Scale *= 4
		left, err := c.PrepareDiagram(t.Context(), frame(view), 8, 16)
		if err != nil {
			t.Fatal(err)
		}
		view.X = 1e6
		right, err := c.PrepareDiagram(t.Context(), frame(view), 8, 16)
		if err != nil || right.Tile == nil || right.Tile.View.X >= view.X {
			t.Fatalf("pan crop was not clamped: %+v, %v", right.Tile, err)
		}
		view.X = 2e6
		edge, err := c.PrepareDiagram(t.Context(), frame(view), 8, 16)
		if err != nil || !bytes.Equal(edge.PNG, right.PNG) {
			t.Fatalf("pan past edge changed raster: %v", err)
		}
		if bytes.Equal(fit.PNG, left.PNG) || bytes.Equal(left.PNG, right.PNG) {
			t.Fatal("fit, zoom and pan did not produce different rasters")
		}
	}
	text := c.Render(t.Context(), "flowchart LR\n A --> B", 80, ansi.GraphemeWidth)
	if text.Status != OK || starts.Load() != 1 {
		t.Fatalf("text request after raster: %v, %d starts", text.Status, starts.Load())
	}
}

func TestRasterReplyAboveTextFrameAndFollowingReply(t *testing.T) {
	const width, height = 640, 384
	var encoded bytes.Buffer
	encoder := png.Encoder{CompressionLevel: png.NoCompression}
	if err := encoder.Encode(&encoded, image.NewNRGBA(image.Rect(0, 0, width, height))); err != nil {
		t.Fatal(err)
	}
	if encoded.Len() <= maxResponse || encoded.Len() > chatimage.MaxPreviewBytes {
		t.Fatalf("wrong fixture size: %d bytes", encoded.Len())
	}
	view := chatimage.DiagramView{Scale: 1}
	req := request{Version: protocol, Artifact: graphicsHash(), ID: 1, Raster: &rasterCrop{view, width, height}}
	head := rasterHeader{chatimage.DiagramTile{View: view, Width: width, Height: height}, "png", encoded.Len()}
	var stream bytes.Buffer
	if err := writeWorkerReply(&stream, response{Version: protocol, Artifact: req.Artifact, ID: req.ID,
		Result: Result{Status: OK, raster: &rasterReply{head, encoded.Bytes()}}}, false); err != nil {
		t.Fatal(err)
	}
	cut := bytes.Clone(stream.Bytes()[:stream.Len()-1])
	if _, err := readWorkerResponse(bytes.NewReader(cut), req, ansi.GraphemeWidth); err != errProtocol {
		t.Fatalf("truncated binary reply: %v", err)
	}
	wrongCrop := req
	wrongCrop.Raster = &rasterCrop{view, width - 1, height}
	if _, err := readWorkerResponse(bytes.NewReader(stream.Bytes()), wrongCrop, ansi.GraphemeWidth); err != errProtocol {
		t.Fatalf("wrong crop dimensions accepted: %v", err)
	}
	following := request{Version: protocol, Artifact: moduleHash(), ID: 2, Width: 80}
	if err := writeWorkerReply(&stream, response{Version: protocol, Artifact: following.Artifact, ID: following.ID,
		Result: Result{Status: OK, Lines: []string{"following"}}}, false); err != nil {
		t.Fatal(err)
	}
	got, err := readWorkerResponse(&stream, req, ansi.GraphemeWidth)
	if err != nil || got.Result.raster == nil || !bytes.Equal(got.Result.raster.png, encoded.Bytes()) {
		t.Fatalf("binary reply: %v", err)
	}
	text, err := readWorkerResponse(&stream, following, ansi.GraphemeWidth)
	if err != nil || text.Result.Lines[0] != "following" || stream.Len() != 0 {
		t.Fatalf("following reply: %+v, %v", text, err)
	}
}

func TestRasterCancelDrainsCompleteReply(t *testing.T) {
	// The worker has committed its header when cancellation arrives. It
	// must be possible to drain the payload and read the following reply.
	input, toWorker := io.Pipe()
	fromWorker, output := io.Pipe()
	defer func() { _ = input.Close(); _ = toWorker.Close(); _ = fromWorker.Close(); _ = output.Close() }()
	p := &workerProcess{stdin: toWorker, stdout: bufio.NewReader(fromWorker)}
	req := request{Version: protocol, Artifact: graphicsHash(), ID: 9, Raster: &rasterCrop{Width: 32, Height: 32}}
	next := request{Version: protocol, Artifact: moduleHash(), ID: 10, Width: 80}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	var payload bytes.Buffer
	if err := png.Encode(&payload, image.NewRGBA(image.Rect(0, 0, 32, 32))); err != nil {
		t.Fatal(err)
	}
	end := make(chan error, 1)
	go func() {
		defer func() { _ = output.Close() }()
		end <- func() error {
			if _, err := readFrame(input, maxRequest); err != nil {
				return err
			}
			header := rasterHeader{chatimage.DiagramTile{View: chatimage.DiagramView{Scale: 1}, Width: 32, Height: 32}, "png", payload.Len()}
			if err := writeFrame(output, response{Version: protocol, Artifact: req.Artifact, ID: req.ID, Result: Result{Status: OK}, Raster: &header}, maxResponse); err != nil {
				return err
			}
			cancel()
			bytes, err := readFrame(input, maxRequest)
			var stop request
			if err != nil || strictJSON(bytes, &stop) != nil || !stop.Cancel || stop.ID != req.ID {
				return errProtocol
			}
			if _, err := io.Copy(output, &payload); err != nil {
				return err
			}
			if _, err := readFrame(input, maxRequest); err != nil {
				return err
			}
			return writeWorkerReply(output, response{Version: protocol, Artifact: next.Artifact, ID: next.ID, Result: Result{Status: OK, Lines: []string{"following"}}}, false)
		}()
	}()
	reply, gaveUp := workerExchange(ctx, p, req, ansi.GraphemeWidth, time.After(exchangeFailSafe))
	if !gaveUp || reply.err != nil || reply.resp.Result.raster == nil {
		t.Fatalf("cancelled raster reply was not drained: %v, gaveUp=%t", reply.err, gaveUp)
	}
	reply, gaveUp = workerExchange(t.Context(), p, next, ansi.GraphemeWidth, time.After(exchangeFailSafe))
	if gaveUp || reply.err != nil || len(reply.resp.Result.Lines) != 1 || reply.resp.Result.Lines[0] != "following" {
		t.Fatalf("following text reply: %+v", reply)
	}
	if err := <-end; err != nil {
		t.Fatal(err)
	}
}
