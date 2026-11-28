package chatimage

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/color/palette"
	"image/gif"
	"image/jpeg"
	"image/png"
	"testing"
)

func jpegOf(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// gifOf is a w×h animated GIF: two frames, the second red.
func gifOf(t *testing.T, w, h int) []byte {
	t.Helper()
	first := image.NewPaletted(image.Rect(0, 0, w, h), palette.Plan9)
	second := image.NewPaletted(image.Rect(0, 0, w, h), palette.Plan9)
	for i := range second.Pix {
		second.Pix[i] = uint8(second.Palette.Index(color.RGBA{R: 255, A: 255}))
	}
	var b bytes.Buffer
	if err := gif.EncodeAll(&b, &gif.GIF{Image: []*image.Paletted{first, second}, Delay: []int{10, 10}}); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// The host decodes PNG, JPEG and a GIF's first frame, chosen by the file's
// own signature, and says which.
func TestPrepareDecodesPNGJPEGAndAGIFsFirstFrame(t *testing.T) {
	for _, c := range []struct {
		name string
		data []byte
		want string
	}{
		{"png", pngOf(t, 40, 20, color.NRGBA{A: 255}), FormatPNG},
		{"jpeg", jpegOf(t, 40, 20), FormatJPEG},
		{"gif", gifOf(t, 40, 20), FormatGIF},
	} {
		p, err := Prepare(c.data, 10, 20, 60, 30)
		if err != nil || p.Format != c.want || p.Cols != 4 || p.Rows != 1 {
			t.Fatalf("%s: %+v %v", c.name, p, err)
		}
		img, err := png.Decode(bytes.NewReader(p.PNG))
		if err != nil || img.Bounds().Dx() != 40 {
			t.Fatalf("%s: re-encoded %v %v", c.name, img.Bounds(), err)
		}
		if c.name == "gif" {
			// The first frame (black), never the second (red).
			if r, _, _, _ := img.At(5, 5).RGBA(); r != 0 {
				t.Fatalf("gif shows a later frame: %v", img.At(5, 5))
			}
		}
	}
}

// Every format's size is read before decoding, and a name never decides:
// a "GIF" whose bytes are not one is not an image.
func TestPrepareChecksEveryFormatBeforeDecoding(t *testing.T) {
	huge := gifOf(t, 1, 1)
	// The logical screen width and height follow the 6-byte signature.
	binary.LittleEndian.PutUint16(huge[6:8], 5000)
	binary.LittleEndian.PutUint16(huge[8:10], 5000)
	if _, err := Prepare(huge, 10, 20, 60, 30); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("oversized GIF screen: %v", err)
	}
	for _, data := range [][]byte{{0xff, 0xd8, 0xff, 0x00}, []byte("%PDF-1.7"), []byte("GIF8")} {
		if _, err := Prepare(data, 10, 20, 60, 30); !errors.Is(err, ErrNotPNG) {
			t.Fatalf("%q: %v", data, err)
		}
	}
	// A GIF signature with nonsense after it declares an absurd screen: it
	// is refused from its header, before any pixel is decoded.
	if _, err := Prepare([]byte("GIF89a not a gif"), 10, 20, 60, 30); !errors.Is(err, ErrTooLarge) && !errors.Is(err, ErrNotPNG) {
		t.Fatalf("GIF signature with nonsense: %v", err)
	}
}

// A ready frame may name the decoded format, and only a known one.
func TestReadyFrameFormat(t *testing.T) {
	base := Frame{V: ProtocolVersion, Op: OpReady, Generation: 1, Request: 1, Token: "t1", ID: 7, Cols: 2, Rows: 1}
	for format, ok := range map[string]bool{"": true, FormatPNG: true, FormatJPEG: true, FormatGIF: true, "webp": false} {
		f := base
		f.Format = format
		if err := f.Validate(); (err == nil) != ok {
			t.Errorf("format %q: %v", format, err)
		}
	}
	f := Frame{V: ProtocolVersion, Op: OpRelease, Token: "t1", Format: FormatGIF}
	if f.Validate() == nil {
		t.Error("a release carried a format")
	}
}
