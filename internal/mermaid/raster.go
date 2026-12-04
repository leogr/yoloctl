package mermaid

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"image/png"
	"io"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/leogr/yoloctl/internal/chatimage"
	"github.com/leogr/yoloctl/internal/mermaid/admit"
	"github.com/tetratelabs/wazero"
)

//go:embed wasm/mermaid-graphics.wasm
var graphicsArtifact []byte

var graphicsHash = sync.OnceValue(func() string {
	digest := sha256.Sum256(graphicsArtifact)
	return hex.EncodeToString(digest[:])
})

type rasterCrop struct {
	chatimage.DiagramView
	Width, Height int
}

func (c rasterCrop) valid() bool {
	return c.Valid() && chatimage.ValidPixels(c.Width, c.Height)
}

type rasterHeader struct {
	chatimage.DiagramTile
	Encoding string
	Bytes    int
}

type rasterReply struct {
	header rasterHeader
	png    []byte
}

// PrepareDiagram renders exactly the requested viewport at the host's measured
// cell size. No source path, URL, terminal bytes or uploaded image enters this path.
func (c *Client) PrepareDiagram(ctx context.Context, f chatimage.Frame, cellW, cellH int) (chatimage.Prepared, error) {
	if c.hostOnly != nil && !c.hostOnly() || f.Op != chatimage.OpDiagram || f.Validate() != nil || cellW < 1 || cellH < 1 || f.MaxCols > chatimage.MaxDecodePixels/cellW || f.MaxRows > chatimage.MaxDecodePixels/cellH {
		return chatimage.Prepared{}, errors.New("invalid diagram viewport")
	}
	source := f.Diagram.Text
	crop := rasterCrop{f.Diagram.View, f.MaxCols * cellW, f.MaxRows * cellH}
	if !crop.valid() {
		return chatimage.Prepared{}, chatimage.ErrTooLarge
	}
	if !validSource(source) || !admit.Check(source).Admitted() {
		return chatimage.Prepared{}, errors.New("diagram source is unsupported")
	}
	generation := c.generation.Load()
	select {
	case c.slot <- struct{}{}:
	case <-ctx.Done():
		return chatimage.Prepared{}, ctx.Err()
	}
	req := request{Version: protocol, Artifact: graphicsHash(), ID: c.requestID.Add(1), Source: source, Raster: &crop}
	deadline := c.now().Add(time.Duration(c.guard.Load()))
	done := make(chan Result, 1)
	go func() {
		result := c.exchange(ctx, req, deadline, ansi.GraphemeWidth, generation)
		<-c.slot // keep the worker until the binary reply drains or is discarded
		done <- result
	}()
	select {
	case result := <-done:
		if result.raster == nil {
			return chatimage.Prepared{}, fmt.Errorf("mermaid image: %s", result.Note())
		}
		return chatimage.Prepared{PNG: result.raster.png, Format: chatimage.FormatPNG, Cols: f.MaxCols, Rows: f.MaxRows,
			Tile: &result.raster.header.DiagramTile}, nil
	case <-ctx.Done():
		return chatimage.Prepared{}, ctx.Err()
	}
}

func renderRaster(ctx context.Context, runtime wazero.Runtime, compiled wazero.CompiledModule, req request) Result {
	crop := *req.Raster
	const metadata = 3 * 8 // little-endian float64 scale, x and y
	raster := boundedBuffer{limit: metadata + chatimage.MaxPreviewBytes}
	diagnostic := boundedBuffer{limit: 4096}
	theme := "light"
	if crop.Dark {
		theme = "dark"
	}
	f64 := func(v float64) string { return strconv.FormatFloat(v, 'g', -1, 64) }
	module, err := runtime.InstantiateModule(ctx, compiled, wazero.NewModuleConfig().
		WithName("").WithArgs("mermaid-graphics", strconv.Itoa(crop.Width), strconv.Itoa(crop.Height),
		f64(crop.Scale), f64(crop.X), f64(crop.Y), theme).
		WithStdin(strings.NewReader(admit.RendererSource(req.Source))).WithStdout(&raster).WithStderr(&diagnostic))
	if module != nil {
		_ = module.Close(ctx)
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return Result{Status: Timeout}
	}
	if err != nil || raster.overflow || diagnostic.overflow || raster.Len() <= metadata {
		return Result{Status: Failed}
	}
	content := raster.Bytes()
	value := func(at int) float64 { return math.Float64frombits(binary.LittleEndian.Uint64(content[at:])) }
	tile := chatimage.DiagramTile{View: chatimage.DiagramView{Scale: value(0), X: value(8), Y: value(16), Dark: crop.Dark},
		Width: crop.Width, Height: crop.Height}
	data := content[metadata:]
	header := rasterHeader{DiagramTile: tile, Encoding: chatimage.FormatPNG, Bytes: len(data)}
	if !validRasterHeader(header, crop) || !validPNGSize(data, crop.Width, crop.Height) {
		return Result{Status: Failed}
	}
	return Result{Status: OK, raster: &rasterReply{header, data}}
}

func validRasterHeader(h rasterHeader, crop rasterCrop) bool {
	return h.Valid() && h.Width == crop.Width && h.Height == crop.Height && h.View.Dark == crop.Dark &&
		h.Encoding == chatimage.FormatPNG && h.Bytes > 0 && h.Bytes <= chatimage.MaxPreviewBytes
}

func validPNGSize(data []byte, width, height int) bool {
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	return err == nil && cfg.Width == width && cfg.Height == height
}

func readRaster(in io.Reader, req request, resp response) (response, error) {
	if resp.Result.Status != OK || resp.Grid != nil || len(resp.Result.Lines) != 0 || resp.Result.NeedCols != 0 ||
		!validRasterHeader(*resp.Raster, *req.Raster) {
		return resp, errProtocol
	}
	data := make([]byte, resp.Raster.Bytes)
	if _, err := io.ReadFull(in, data); err != nil || !validPNGSize(data, resp.Raster.Width, resp.Raster.Height) {
		return resp, errProtocol
	}
	if _, err := png.Decode(bytes.NewReader(data)); err != nil {
		return resp, errProtocol
	}
	resp.Result.raster = &rasterReply{*resp.Raster, data}
	return resp, nil
}
