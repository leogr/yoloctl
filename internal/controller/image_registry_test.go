package controller

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	cd "github.com/containerd/containerd/v2/client"
	"github.com/containerd/containerd/v2/core/images"
	"github.com/containerd/errdefs"
	digest "github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
)

type noLocalImages struct{ images.Store }

func (noLocalImages) Get(context.Context, string) (images.Image, error) {
	return images.Image{}, errdefs.ErrNotFound
}

type pipeListener struct {
	conns  chan net.Conn
	closed context.Context
	close  context.CancelFunc
}

func (l pipeListener) Accept() (net.Conn, error) {
	select {
	case conn := <-l.conns:
		return conn, nil
	case <-l.closed.Done():
		return nil, net.ErrClosed
	}
}
func (l pipeListener) Close() error   { l.close(); return nil }
func (l pipeListener) Addr() net.Addr { return &net.TCPAddr{} }

// serveRegistry answers connections to registries and sign-in servers with
// handler, in memory, so that waiting runs on the bubble's virtual clock.
func serveRegistry(t *testing.T, handler http.HandlerFunc) {
	closed, closeListener := context.WithCancel(context.Background())
	listener := pipeListener{make(chan net.Conn), closed, closeListener}
	server := &http.Server{Handler: handler}
	server.SetKeepAlivesEnabled(false)
	served := make(chan struct{})
	go func() { defer close(served); _ = server.Serve(listener) }()
	inMemory := func(transport *http.Transport) *http.Transport {
		transport.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
			conn, peer := net.Pipe()
			select {
			case listener.conns <- peer:
				return conn, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return transport
	}
	registry, signIn := newRegistryTransport, http.DefaultTransport
	newRegistryTransport = func() *http.Transport { return inMemory(registry()) }
	http.DefaultTransport = inMemory(signIn.(*http.Transport).Clone())
	t.Cleanup(func() {
		newRegistryTransport, http.DefaultTransport = registry, signIn
		_ = server.Close()
		<-served
	})
}

func TestSlowRegistryIsWaitedForUntilTheCallerStops(t *testing.T) {
	const answer = 5 * time.Minute
	want := digest.FromString("manifest")
	local, err := cd.New("", cd.WithServices(cd.WithImageStore(noLocalImages{})))
	if err != nil {
		t.Fatal(err)
	}
	backend := &NativeImageBackend{Containerd: local}
	resolve := map[string]func(context.Context, string) (string, string, error){
		"missing base": backend.Resolve,
		"remote image": backend.ResolveRemote,
	}
	for name, ask := range resolve {
		for _, slow := range []string{"registry", "sign-in"} {
			for _, stop := range []bool{false, true} {
				title := name + ", slow " + slow
				if stop {
					title += ", caller stops"
				}
				t.Run(title, func(t *testing.T) {
					synctest.Test(t, func(t *testing.T) {
						var hungUp time.Duration
						start := time.Now()
						wait := func(r *http.Request) {
							select {
							case <-time.After(answer):
							case <-r.Context().Done():
								hungUp = time.Since(start)
							}
						}
						serveRegistry(t, func(w http.ResponseWriter, r *http.Request) {
							switch {
							case r.URL.Path == "/token":
								wait(r)
								_, _ = io.WriteString(w, `{"token":"test"}`)
							case slow == "sign-in" && r.Header.Get("Authorization") == "":
								w.Header().Set("WWW-Authenticate", `Bearer realm="http://localhost:5001/token",service="test"`)
								w.WriteHeader(http.StatusUnauthorized)
							default:
								if slow == "registry" {
									wait(r)
								}
								w.Header().Set("Content-Type", ocispec.MediaTypeImageManifest)
								w.Header().Set("Docker-Content-Digest", want.String())
								w.Header().Set("Content-Length", "8")
							}
						})
						ctx, cancel := context.WithCancel(t.Context())
						defer cancel()
						if stop {
							time.AfterFunc(time.Minute, cancel)
						}
						got, _, err := ask(ctx, "localhost:5000/team/base:1")
						took := time.Since(start)
						if stop {
							synctest.Wait()
							if !errors.Is(err, context.Canceled) || took != time.Minute || hungUp != time.Minute {
								t.Fatalf("the request outlived its caller: returned after %v, connection closed after %v: %v", took, hungUp, err)
							}
							return
						}
						if err != nil || got != want.String() || took != answer {
							t.Fatalf("got %q after %v: %v", got, took, err)
						}
					})
				})
			}
		}
	}
}
