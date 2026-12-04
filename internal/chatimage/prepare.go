package chatimage

import (
	"bytes"
	"encoding/base64"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"math"
	"strconv"
	"strings"
)

// Formats the host decodes; a GIF previews its first frame.
const (
	FormatPNG  = "png"
	FormatJPEG = "jpeg"
	FormatGIF  = "gif"
)

// Preview bounds: a preview spans at most MaxPreviewCells columns and rows,
// since every placeholder cell names its row and column with one of the
// Kitty diacritics and a ready frame carries at most that many rows. The
// re-encoded PNG is at most 2 MiB, decoded from at most 16 Mi source pixels.
const (
	MaxPreviewCells    = 256
	MaxPreviewBytes    = 2 << 20
	MaxDecodePixels    = 16 << 20
	transmitChunkBytes = 4096 // base64 characters per graphics command
)

// Errors a preparation can end with; the broker maps them to control codes.
var (
	ErrNotPNG   = errors.New("chatimage: not a PNG, JPEG or GIF image")
	ErrTooLarge = errors.New("chatimage: image too large")
)

// Prepared is a preview ready to transmit: a host-made PNG and the cell area
// it fills.
type Prepared struct {
	PNG        []byte
	Cols, Rows int
	Format     string // what was decoded: FormatPNG, FormatJPEG or FormatGIF
	Animated   bool   // a GIF with more than one frame; its first is shown
	Tile       *DiagramTile
}

// Prepare checks the dimensions before a single full decode and fits the
// image, keeping its aspect ratio, inside at most cols×rows cells (each at
// most MaxPreviewCells) at the measured cell size and inside its own pixel
// size: whichever bound binds first, the area's width, its height or the
// image itself, sets the scale, so a small picture is never enlarged and a
// tall one never overflows the rows it was given. The cell area it fills is
// the scaled picture rounded up to whole cells. It re-encodes the image with
// Go's encoder at that scaled size, and smaller still when the PNG would
// exceed MaxPreviewBytes; the uploader's bytes never reach the terminal.
func Prepare(data []byte, cellW, cellH, cols, rows int) (Prepared, error) {
	if cellW < 1 || cellH < 1 || cols < 1 || rows < 1 {
		return Prepared{}, errors.New("chatimage: unknown cell geometry")
	}
	format, decodeConfig, decode := decoderFor(data)
	if decodeConfig == nil {
		return Prepared{}, ErrNotPNG
	}
	// The size is read before any pixel is decoded, for every format.
	cfg, err := decodeConfig(bytes.NewReader(data))
	if err != nil {
		return Prepared{}, ErrNotPNG
	}
	if cfg.Width < 1 || cfg.Height < 1 || cfg.Width > MaxDecodePixels/cfg.Height {
		return Prepared{}, ErrTooLarge
	}
	src, err := decode(bytes.NewReader(data))
	if err != nil {
		return Prepared{}, ErrNotPNG
	}
	if format == FormatGIF {
		// gif.Decode returns the first frame only, placed within the
		// image's logical screen: draw it on a canvas of that size. An
		// opaque frame shows the declared background around it; a frame
		// with a transparent colour stays transparent there.
		canvas := image.NewRGBA(image.Rect(0, 0, cfg.Width, cfg.Height))
		if bg, ok := gifBackground(data); ok && !hasTransparency(src) {
			draw.Draw(canvas, canvas.Bounds(), image.NewUniform(bg), image.Point{}, draw.Src)
		}
		draw.Draw(canvas, src.Bounds().Intersect(canvas.Bounds()), src, src.Bounds().Min, draw.Src)
		src = canvas
	}
	tw, th := fit(cfg.Width, cfg.Height, min(cols, MaxPreviewCells)*cellW, min(rows, MaxPreviewCells)*cellH)
	cols, rows = (tw+cellW-1)/cellW, (th+cellH-1)/cellH
	b := src.Bounds()
	rgba := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(rgba, rgba.Bounds(), src, b.Min, draw.Src)
	for {
		var buf bytes.Buffer
		if err := png.Encode(&buf, downscale(rgba, tw, th)); err != nil {
			return Prepared{}, err
		}
		if buf.Len() <= MaxPreviewBytes {
			return Prepared{PNG: buf.Bytes(), Cols: cols, Rows: rows, Format: format, Animated: format == FormatGIF && gifFrames(data) > 1}, nil
		}
		if tw == 1 && th == 1 {
			return Prepared{}, ErrTooLarge
		}
		// Fewer pixels in proportion to the excess, at least a tenth fewer.
		f := math.Sqrt(float64(MaxPreviewBytes)/float64(buf.Len())) * 0.9
		tw, th = max(1, int(float64(tw)*f)), max(1, int(float64(th)*f))
	}
}

// decoderFor picks the decoder by the file's own signature, never its name:
// PNG, JPEG or GIF; nil for anything else.
func decoderFor(data []byte) (string, func(r io.Reader) (image.Config, error), func(r io.Reader) (image.Image, error)) {
	switch {
	case bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")):
		return FormatPNG, png.DecodeConfig, png.Decode
	case bytes.HasPrefix(data, []byte{0xff, 0xd8, 0xff}):
		return FormatJPEG, jpeg.DecodeConfig, jpeg.Decode
	case bytes.HasPrefix(data, []byte("GIF87a")) || bytes.HasPrefix(data, []byte("GIF89a")):
		return FormatGIF, gif.DecodeConfig, gif.Decode
	}
	return "", nil, nil
}

// fit scales a w×h picture, keeping its aspect ratio, to the largest size
// within boxW×boxH and within w×h itself (never enlarged): the binding bound
// is whichever leaves the smaller scale. Both results are at least 1.
func fit(w, h, boxW, boxH int) (int, int) {
	tw, th := w, h
	// Compare w/boxW with h/boxH without division: the larger ratio binds.
	if tw > boxW || th > boxH {
		if int64(w)*int64(boxH) >= int64(h)*int64(boxW) {
			tw, th = boxW, int(int64(h)*int64(boxW)/int64(w))
		} else {
			tw, th = int(int64(w)*int64(boxH)/int64(h)), boxH
		}
	}
	return max(tw, 1), max(th, 1)
}

// downscale averages each target pixel's source area (premultiplied), so
// alpha edges do not darken. tw ≤ width and th ≤ height.
func downscale(rgba *image.RGBA, tw, th int) *image.NRGBA {
	w, h := rgba.Rect.Dx(), rgba.Rect.Dy()
	out := image.NewNRGBA(image.Rect(0, 0, tw, th))
	for ty := 0; ty < th; ty++ {
		y0, y1 := ty*h/th, max(ty*h/th+1, (ty+1)*h/th)
		for tx := 0; tx < tw; tx++ {
			x0, x1 := tx*w/tw, max(tx*w/tw+1, (tx+1)*w/tw)
			var r, g, bl, a, n uint64
			for y := y0; y < y1; y++ {
				row := rgba.Pix[y*rgba.Stride:]
				for x := x0; x < x1; x++ {
					p := row[x*4 : x*4+4]
					r, g, bl, a = r+uint64(p[0]), g+uint64(p[1]), bl+uint64(p[2]), a+uint64(p[3])
					n++
				}
			}
			o := out.Pix[ty*out.Stride+tx*4:]
			if a == 0 {
				o[0], o[1], o[2], o[3] = 0, 0, 0, 0
				continue
			}
			// Un-premultiply the averaged colour.
			o[0], o[1], o[2], o[3] = uint8(r*255/a), uint8(g*255/a), uint8(bl*255/a), uint8(a/n)
		}
	}
	return out
}

// TransmitSequence is the complete Kitty graphics command sequence that
// transmits p directly as PNG under id and creates a virtual placement of
// p.Cols×p.Rows cells for Unicode placeholders, quietly. It is one string so
// the host writes it without interleaving other output between chunks.
func TransmitSequence(id uint32, p Prepared) string {
	payload := base64.StdEncoding.EncodeToString(p.PNG)
	var b strings.Builder
	first := true
	for len(payload) > 0 {
		chunk := payload[:min(len(payload), transmitChunkBytes)]
		payload = payload[len(chunk):]
		more := "0"
		if len(payload) > 0 {
			more = "1"
		}
		b.WriteString("\x1b_G")
		if first {
			b.WriteString("a=T,f=100,t=d,q=2,U=1,i=" + strconv.FormatUint(uint64(id), 10) +
				",c=" + strconv.Itoa(p.Cols) + ",r=" + strconv.Itoa(p.Rows) + ",")
			first = false
		}
		b.WriteString("m=" + more + ";" + chunk + "\x1b\\")
	}
	return b.String()
}

// DeleteSequence deletes the image with id and frees its data, quietly. It
// names only that ID, never all images.
func DeleteSequence(id uint32) string {
	return "\x1b_Ga=d,d=I,q=2,i=" + strconv.FormatUint(uint64(id), 10) + "\x1b\\"
}

// gifBackground is the colour a GIF's logical screen descriptor declares as
// its background: the global colour table's entry at the background index.
// A GIF without a global table, or whose index is outside it, has none.
func gifBackground(data []byte) (color.RGBA, bool) {
	const screen = 6 + 7 // signature, then width, height, flags, index, aspect
	if len(data) < screen || data[10]&0x80 == 0 {
		return color.RGBA{}, false
	}
	entries := 2 << (data[10] & 7)
	at := screen + 3*int(data[11])
	if int(data[11]) >= entries || len(data) < at+3 {
		return color.RGBA{}, false
	}
	return color.RGBA{R: data[at], G: data[at+1], B: data[at+2], A: 255}, true
}

// hasTransparency reports whether a decoded GIF frame's palette has a
// transparent colour.
func hasTransparency(img image.Image) bool {
	p, ok := img.(*image.Paletted)
	if !ok {
		return true
	}
	for _, c := range p.Palette {
		if _, _, _, a := c.RGBA(); a != 0xffff {
			return true
		}
	}
	return false
}

// gifFrames counts a GIF's frames, up to two, by walking its blocks without
// decoding any: an image descriptor (0x2C) skips its local colour table and
// its data sub-blocks, an extension (0x21) its sub-blocks. A file cut short
// counts what it holds.
func gifFrames(data []byte) int {
	const screen = 6 + 7
	if len(data) < screen {
		return 0
	}
	at := screen
	if data[10]&0x80 != 0 {
		at += 3 * (2 << (data[10] & 7))
	}
	// subBlocks skips data sub-blocks from i to past their terminator.
	subBlocks := func(i int) int {
		for i < len(data) && data[i] != 0 {
			i += 1 + int(data[i])
		}
		return i + 1
	}
	frames := 0
	for at < len(data) && frames < 2 {
		switch data[at] {
		case 0x2C:
			frames++
			if at+10 > len(data) {
				return frames
			}
			flags := data[at+9]
			at += 10
			if flags&0x80 != 0 {
				at += 3 * (2 << (flags & 7))
			}
			at = subBlocks(at + 1) // the LZW code size, then the data
		case 0x21:
			at = subBlocks(at + 2)
		default: // the trailer, or anything else: no more frames
			return frames
		}
	}
	return frames
}
