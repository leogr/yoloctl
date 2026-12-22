package hostintegration

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"image"
	"image/png"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func imageFixture(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 3, 2))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestDesktopPayloadValidation(t *testing.T) {
	for _, s := range []string{"https://example.org/path?a=b#c", "http://localhost:8080/", "http://[::1]:8080/", "https://example.org/?v=$(id)&q='quoted'"} {
		if err := ValidateURL(s); err != nil {
			t.Fatalf("valid URL %q: %v", s, err)
		}
	}
	for _, s := range []string{"", "file:///etc/passwd", "javascript:alert(1)", "--help", "https:///path", "https://user:password@example.org/", "https://example.org/\x1b[2J", "https://example.org/\n", "https://example.org/a b", "https://example.org/\u202eabc", "https://example.org/\xff", "https://example.org/" + strings.Repeat("x", MaxURLBytes)} {
		if err := ValidateURL(s); err == nil {
			t.Fatalf("accepted URL %q", s)
		}
	}
	valid := imageFixture(t)
	if err := ValidateImage(valid); err != nil {
		t.Fatal(err)
	}
	for _, p := range [][]byte{nil, []byte("text"), valid[:len(valid)-4], bytes.Repeat([]byte{0}, MaxImageBytes+1)} {
		if err := ValidateImage(p); err == nil {
			t.Fatal("accepted invalid/oversized image")
		}
	}
	got, err := decodeDarwinImage("«data PNGf" + hex.EncodeToString(valid) + "»")
	if err != nil || !bytes.Equal(got, valid) {
		t.Fatalf("macOS data decode: %v", err)
	}
	for _, s := range []string{"", "«data TIFF0000»", "«data PNGfxx»", "«data PNGf00»"} {
		if _, err := decodeDarwinImage(s); err == nil {
			t.Fatalf("accepted bad macOS response %q", s)
		}
	}
}

func TestHostBrowserPassesOneLiteralArgument(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux opener dispatch; no actual desktop is launched")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "args")
	t.Setenv("PATH", dir)
	t.Setenv("YOLOCTL_TEST_HOST_ARGS", path)
	if err := os.WriteFile(filepath.Join(dir, "xdg-open"), []byte("#!/bin/sh\nprintf '%s\\n' \"$#\" \"$@\" > \"$YOLOCTL_TEST_HOST_ARGS\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	value := "https://example.org/?v=$(id)&q='quoted'"
	if err := OpenURL(context.Background(), value); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != "1\n"+value+"\n" {
		t.Fatalf("opener argv=%q: %v", got, err)
	}
}

func TestHostImageReaderRequestsOfferedPNGTarget(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux clipboard dispatch; macOS data decoding is tested separately")
	}
	dir := t.TempDir()
	data := imageFixture(t)
	imagePath, argsPath := filepath.Join(dir, "image.png"), filepath.Join(dir, "args")
	if err := os.WriteFile(imagePath, data, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	t.Setenv("YOLOCTL_TEST_IMAGE", imagePath)
	t.Setenv("YOLOCTL_TEST_ARGS", argsPath)
	script := []byte("#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$YOLOCTL_TEST_ARGS\"\ncase \"$*\" in *--list-types*|*TARGETS*) printf 'image/png\\n';; *) /bin/cat \"$YOLOCTL_TEST_IMAGE\";; esac\n")
	for _, backend := range []string{"wl-paste", "xclip"} {
		if err := os.WriteFile(filepath.Join(dir, backend), script, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct{ wayland, display, args string }{
		{"wayland-0", ":0", "--no-newline\n--type\nimage/png\n"},
		{"", ":0", "-selection\nclipboard\n-target\nimage/png\n-out\n"},
	} {
		t.Setenv("WAYLAND_DISPLAY", tc.wayland)
		t.Setenv("DISPLAY", tc.display)
		got, err := ReadImage(context.Background())
		if err != nil || got.Path != "" || !bytes.Equal(got.Data, data) {
			t.Fatalf("read image: %v", err)
		}
		args, _ := os.ReadFile(argsPath)
		if string(args) != tc.args {
			t.Fatalf("clipboard request=%q", args)
		}
	}
	t.Setenv("WAYLAND_DISPLAY", "")
	t.Setenv("DISPLAY", "")
	if _, err := ReadImage(context.Background()); !errors.Is(err, ErrNoImage) {
		t.Fatalf("headless paste: %v", err)
	}
}

// A copied picture often names its source too. Its pixels are read when that
// source is no PNG; one of several files is never picked.
func TestHostImageReaderTakesThePixelsBesideAnotherFile(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux clipboard dispatch; no real desktop")
	}
	dir, data := t.TempDir(), imageFixture(t)
	t.Setenv("PATH", dir)
	t.Setenv("WAYLAND_DISPLAY", "")
	t.Setenv("DISPLAY", ":0")
	t.Setenv("YOLOCTL_TEST_DIR", dir)
	script := []byte("#!/bin/sh\ncase \"$*\" in\n*TARGETS*) printf 'text/uri-list\\ntext/plain\\n%s\\n' \"$YOLOCTL_TEST_PIXELS\";;\n*image/png*) /bin/cat \"$YOLOCTL_TEST_DIR/pixels\";;\n*) /bin/cat \"$YOLOCTL_TEST_DIR/uris\";;\nesac\n")
	if err := os.WriteFile(filepath.Join(dir, "xclip"), script, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "copied.png"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	copied, err := filepath.EvalSymlinks(filepath.Join(dir, "copied.png"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, uris, offered, path string
		pixels                    []byte
		want                      bool
	}{
		{"a JPEG file", "file:///home/me/photo.jpg\r\n", "image/png", "", data, true},
		{"a web address", "https://example.com/photo\r\n", "image/png", "", data, true},
		{"an empty list", "\r\n", "image/png", "", data, true},
		{"the PNG file comes first", "file://" + copied + "\r\n", "image/png", copied, []byte("other"), true},
		{"several files", "file:///a.png\r\nfile:///b.jpg\r\n", "image/png", "", data, false},
		{"no pixels offered", "file:///home/me/photo.jpg\r\n", "image/jpeg", "", data, false},
		{"broken pixels", "file:///home/me/photo.jpg\r\n", "image/png", "", []byte("no PNG"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("YOLOCTL_TEST_PIXELS", tc.offered)
			for name, p := range map[string][]byte{"pixels": tc.pixels, "uris": []byte(tc.uris)} {
				if err := os.WriteFile(filepath.Join(dir, name), p, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			got, err := ReadImage(context.Background())
			if (err == nil) != tc.want || tc.want && (got.Path != tc.path || !bytes.Equal(got.Data, data)) {
				t.Fatalf("path=%q, %d bytes, %v", got.Path, len(got.Data), err)
			}
		})
	}
}

func TestHostImageReaderFallsBackToX11WithoutWaylandTool(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux clipboard dispatch; no real desktop")
	}
	dir := t.TempDir()
	data := imageFixture(t)
	imagePath, payloadPath := filepath.Join(dir, "copied image.png"), filepath.Join(dir, "payload")
	if err := os.WriteFile(imagePath, data, 0o600); err != nil {
		t.Fatal(err)
	}
	canonical, err := filepath.EvalSymlinks(imagePath)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir) // Only xclip is installed, even though Wayland is set.
	t.Setenv("WAYLAND_DISPLAY", "wayland-0")
	t.Setenv("DISPLAY", ":0")
	t.Setenv("YOLOCTL_TEST_PAYLOAD", payloadPath)
	script := []byte("#!/bin/sh\ncase \"$*\" in *TARGETS*) printf '%s\\n' \"$YOLOCTL_TEST_TARGETS\";; *) /bin/cat \"$YOLOCTL_TEST_PAYLOAD\";; esac\n")
	if err := os.WriteFile(filepath.Join(dir, "xclip"), script, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, targets, path string
		payload             []byte
	}{
		{"pixels", "image/png\nTARGETS", "", data},
		{"GNOME copied file", "application/vnd.portal.files\napplication/vnd.portal.filetransfer\ntext/uri-list\ntext/plain;charset=utf-8\nx-special/gnome-copied-files\nUTF8_STRING\nTARGETS\nTIMESTAMP", canonical, []byte((&url.URL{Scheme: "file", Path: imagePath}).String() + "\r\n")},
		{"ordinary text", "text/plain\nUTF8_STRING\nTARGETS", "", []byte("ordinary text")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("YOLOCTL_TEST_TARGETS", tc.targets)
			if err := os.WriteFile(payloadPath, tc.payload, 0o600); err != nil {
				t.Fatal(err)
			}
			got, err := ReadImage(context.Background())
			if tc.name == "ordinary text" {
				if !errors.Is(err, ErrNoImage) {
					t.Fatalf("ordinary clipboard must keep Ctrl+V: %v", err)
				}
				return
			}
			if err != nil || got.Path != tc.path || !bytes.Equal(got.Data, data) {
				t.Fatalf("X11 fallback: path=%q err=%v", got.Path, err)
			}
		})
	}
	t.Setenv("DISPLAY", "")
	if _, err := ReadImage(context.Background()); !errors.Is(err, ErrNoImage) {
		t.Fatalf("no usable display should keep Ctrl+V: %v", err)
	}
}

func TestDarwinAliasExpiryStopsTheClipboardRead(t *testing.T) {
	dir := t.TempDir()
	record := filepath.Join(dir, "clipboard-calls")
	t.Setenv("YOLOCTL_TEST_CLIPBOARD_CALLS", record)
	data := imageFixture(t)
	t.Setenv("YOLOCTL_TEST_CLIPBOARD_PNG", "«data PNGf"+hex.EncodeToString(data)+"»")

	for _, stall := range []bool{true, false} {
		name := "ordinary non-alias"
		if stall {
			name = "expired alias query"
		}
		t.Run(name, func(t *testing.T) {
			tool := filepath.Join(dir, "fixture-osascript")
			alias := "exit 1"
			if stall {
				alias = "exec /bin/sleep 30"
			}
			script := `#!/bin/sh
case "$2" in
"POSIX path of (the clipboard as alias)")
	printf 'alias\n' >> "$YOLOCTL_TEST_CLIPBOARD_CALLS"
	` + alias + `
	;;
"get the clipboard as «class PNGf»")
	printf 'png\n' >> "$YOLOCTL_TEST_CLIPBOARD_CALLS"
	printf '%s\n' "$YOLOCTL_TEST_CLIPBOARD_PNG"
	;;
*) exit 2;;
esac
`
			if err := os.WriteFile(tool, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(record, nil, 0600); err != nil {
				t.Fatal(err)
			}
			old := failSafe
			failSafe = 300 * time.Millisecond
			t.Cleanup(func() { failSafe = old })
			got, err := readDarwinClipboard(t.Context(), tool)
			calls, readErr := os.ReadFile(record)
			if readErr != nil {
				t.Fatal(readErr)
			}
			if stall {
				if !errors.Is(err, context.DeadlineExceeded) || len(got.Data) != 0 || string(calls) != "alias\n" {
					t.Fatalf("expired alias fell through: calls %q, image %d bytes, err %v", calls, len(got.Data), err)
				}
			} else if err != nil || !bytes.Equal(got.Data, data) || string(calls) != "alias\npng\n" {
				t.Fatalf("ordinary fallback: calls %q, image %d bytes, err %v", calls, len(got.Data), err)
			}
		})
	}
}
