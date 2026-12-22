//go:build linux && amd64

package firecracker

import (
	"bufio"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/leogr/yoloctl/internal/callerhttp"
)

// A pinned input's download follows its caller: a TLS handshake answered
// after 12 s (past net/http's default 10 s limit) still completes, and the
// caller's cancellation ends a handshake that never comes, closing the
// connection. Virtual clock: no real waiting.
func TestImageInputDownloadFollowsTheCaller(t *testing.T) {
	certificate := httptest.NewTLSServer(http.NotFoundHandler())
	t.Cleanup(certificate.Close)
	clientTLS := certificate.Client().Transport.(*http.Transport).TLSClientConfig
	body := []byte("pinned input bytes")
	sum := sha256.Sum256(body)
	pin := imagePin{URL: certificate.URL + "/ca-certificates.deb", SHA256: hex.EncodeToString(sum[:])}
	oldDial, oldTLS := imageDownloadDial, imageDownloadTLS
	t.Cleanup(func() { imageDownloadDial, imageDownloadTLS = oldDial, oldTLS })
	imageDownloadTLS = clientTLS.Clone()
	for _, scenario := range []string{"late handshake", "cancel handshake"} {
		t.Run(scenario, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
				defer cancel()
				conn, peer := net.Pipe()
				defer func() { _ = conn.Close(); _ = peer.Close() }()
				imageDownloadDial = func(dialCtx context.Context, _, _ string) (net.Conn, error) {
					if dialCtx != ctx {
						t.Error("the download's dial lost the caller's context")
					}
					return conn, nil
				}
				done := make(chan error, 1)
				go func() {
					defer func() { _ = peer.Close() }()
					if scenario == "cancel handshake" {
						n, err := io.Copy(io.Discard, peer) // never answers the handshake
						if n == 0 && err == nil {
							err = errors.New("the peer saw no TLS handshake")
						}
						done <- err
						return
					}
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
				if scenario == "cancel handshake" {
					go func() {
						time.Sleep(2 * time.Second)
						cancel()
					}()
				}
				path, err := fetchImageInput(ctx, imageDownloadClient(ctx, "input"), t.TempDir(), pin)
				if scenario == "cancel handshake" {
					if !errors.Is(err, context.Canceled) || time.Since(start) != 2*time.Second {
						t.Fatal("the download ignored the caller's cancellation", time.Since(start), err)
					}
					synctest.Wait()
					select {
					case err := <-done:
						if err != nil {
							t.Fatal(err)
						}
					default:
						t.Fatal("the download kept the TLS connection open after cancellation")
					}
					return
				}
				if err != nil || time.Since(start) != 12*time.Second {
					t.Fatal("a late TLS handshake failed the download", time.Since(start), err)
				}
				raw, err := os.ReadFile(path)
				if err != nil || string(raw) != string(body) {
					t.Fatalf("downloaded %q, %v", raw, err)
				}
				if err := <-done; err != nil {
					t.Fatal(err)
				}
			})
		})
	}
}

// The inputs of one preparation share a connection to the same host: a slow
// handshake (21 s per handshake to launchpad.net in a live run) is paid once
// per preparation, not once per input.
func TestImageInputsShareAConnection(t *testing.T) {
	bodies := map[string][]byte{"/a.deb": []byte("first input"), "/b.deb": []byte("second input")}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(bodies[r.URL.Path])
	}))
	t.Cleanup(server.Close)
	oldDial, oldTLS := imageDownloadDial, imageDownloadTLS
	t.Cleanup(func() { imageDownloadDial, imageDownloadTLS = oldDial, oldTLS })
	imageDownloadTLS = server.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
	var dials atomic.Int32
	imageDownloadDial = func(ctx context.Context, network, address string) (net.Conn, error) {
		dials.Add(1)
		return callerhttp.Dial(ctx, network, address)
	}
	client := imageDownloadClient(t.Context(), "input")
	defer client.CloseIdleConnections()
	cache := t.TempDir()
	for _, name := range []string{"/a.deb", "/b.deb"} {
		sum := sha256.Sum256(bodies[name])
		if _, err := fetchImageInput(t.Context(), client, cache, imagePin{URL: server.URL + name, SHA256: hex.EncodeToString(sum[:])}); err != nil {
			t.Fatal(name, err)
		}
	}
	if n := dials.Load(); n != 1 {
		t.Fatalf("two inputs opened %d connections, want 1", n)
	}
}

// A failed download names its link, and a retry only where it can help.
func TestImageInputFailureNamesTheNextStep(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/missing.deb":
			w.WriteHeader(http.StatusNotFound)
		case "/removed.deb":
			w.WriteHeader(http.StatusGone)
		case "/busy.deb":
			w.WriteHeader(http.StatusServiceUnavailable)
		case "/cut.deb":
			w.Header().Set("Content-Length", "100")
			_, _ = w.Write([]byte("start"))
		}
	}))
	t.Cleanup(server.Close)
	oldDial, oldTLS := imageDownloadDial, imageDownloadTLS
	t.Cleanup(func() { imageDownloadDial, imageDownloadTLS = oldDial, oldTLS })
	imageDownloadTLS = server.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
	fetch := func(ctx context.Context, name string) string {
		client := imageDownloadClient(ctx, "input")
		defer client.CloseIdleConnections()
		_, err := fetchImageInput(ctx, client, t.TempDir(), imagePin{URL: server.URL + name, SHA256: strings.Repeat("0", 64)})
		if err == nil {
			t.Fatalf("%s: the download succeeded", name)
		}
		return err.Error()
	}
	const gone = ". The file is no longer there. Update yoloctl; if you have the newest release, please report this link."
	for name, want := range map[string]string{
		"/missing.deb": "input download: HTTP 404 from " + server.URL + "/missing.deb" + gone,
		"/removed.deb": "input download: HTTP 410 from " + server.URL + "/removed.deb" + gone,
		"/busy.deb":    "input download: HTTP 503 from " + server.URL + "/busy.deb. Retry the command.",
		"/cut.deb":     "input download: unexpected EOF from " + server.URL + "/cut.deb. Retry the command.",
	} {
		if got := fetch(t.Context(), name); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
	imageDownloadDial = func(context.Context, string, string) (net.Conn, error) { return nil, errors.New("no route to host") }
	if got, want := fetch(t.Context(), "/offline.deb"), `input download: Get "`+server.URL+`/offline.deb": no route to host. Retry the command.`; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if got := fetch(canceled, "/busy.deb"); strings.Contains(got, "Retry") {
		t.Errorf("advice after Ctrl+C: %q", got)
	}
}
