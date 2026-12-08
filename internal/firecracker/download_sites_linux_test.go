//go:build linux && amd64

package firecracker

import (
	"bufio"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// The VM image release download uses the same client as the pinned inputs: a
// TLS handshake answered after 12 s still completes. The body here is not an
// image archive, so the download ends at unpacking, past the handshake.
func TestVMImageDownloadFollowsTheCaller(t *testing.T) {
	certificate := httptest.NewTLSServer(http.NotFoundHandler())
	t.Cleanup(certificate.Close)
	oldDial, oldTLS := imageDownloadDial, imageDownloadTLS
	t.Cleanup(func() { imageDownloadDial, imageDownloadTLS = oldDial, oldTLS })
	imageDownloadTLS = certificate.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
	body := []byte("not an image archive")
	sum := sha256.Sum256(body)
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		conn, peer := net.Pipe()
		defer func() { _ = conn.Close(); _ = peer.Close() }()
		imageDownloadDial = func(context.Context, string, string) (net.Conn, error) { return conn, nil }
		done := make(chan error, 1)
		go func() {
			defer func() { _ = peer.Close() }()
			time.Sleep(12 * time.Second)
			server := tls.Server(peer, certificate.TLS)
			if _, err := http.ReadRequest(bufio.NewReader(server)); err != nil {
				done <- err
				return
			}
			_, err := fmt.Fprintf(server, "HTTP/1.1 200 OK\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s", len(body), body)
			done <- err
		}()
		start := time.Now()
		err := downloadImage(ctx, t.TempDir(), certificate.URL+"/image.tar.gz", hex.EncodeToString(sum[:]))
		if !errors.Is(err, gzip.ErrHeader) || time.Since(start) != 12*time.Second {
			t.Fatal("a late TLS handshake failed the VM image download", time.Since(start), err)
		}
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	})
}

// Only HTTPS redirects are followed, by both downloads.
func TestImageDownloadsRefuseAnHTTPRedirect(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://127.0.0.1:1/file", http.StatusFound)
	}))
	t.Cleanup(server.Close)
	oldDial, oldTLS := imageDownloadDial, imageDownloadTLS
	t.Cleanup(func() { imageDownloadDial, imageDownloadTLS = oldDial, oldTLS })
	imageDownloadTLS = server.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
	sum := strings.Repeat("0", 64)
	if _, err := fetchImageInput(t.Context(), imageDownloadClient(t.Context(), "input"), t.TempDir(), imagePin{URL: server.URL + "/a.deb", SHA256: sum}); err == nil || !strings.Contains(err.Error(), "invalid input redirect") {
		t.Fatalf("the input download followed an http redirect: %v", err)
	}
	if err := downloadImage(t.Context(), t.TempDir(), server.URL+"/image.tar.gz", sum); err == nil || !strings.Contains(err.Error(), "invalid VM image redirect") {
		t.Fatalf("the VM image download followed an http redirect: %v", err)
	}
}
