//go:build linux && amd64

package firecracker

import (
	"context"
	"crypto/tls"
	"errors"
	"net/http"
	"time"

	"github.com/leogr/yoloctl/internal/callerhttp"
)

// The downloads' network seams: tests reach a local TLS server through
// them. A nil imageDownloadTLS keeps the system roots.
var (
	imageDownloadDial = callerhttp.Dial
	imageDownloadTLS  *tls.Config
)

// imageDownloadClient fetches the pinned HTTPS files of one preparation under
// ctx, its context. Its dial and TLS setup follow the caller (callerhttp): a
// slow handshake waits for the caller's deadline or Ctrl+C, never a fixed
// limit. Its requests reuse an idle connection to the same host (a slow
// handshake is paid once per preparation); the caller closes the idle ones
// when it is done. Only HTTPS redirects are followed, at most ten; each
// request keeps its 15-minute bound.
func imageDownloadClient(ctx context.Context, what string) *http.Client {
	transport := callerhttp.Shared(ctx, imageDownloadDial)
	if imageDownloadTLS != nil {
		transport.TLSClientConfig = imageDownloadTLS.Clone()
		transport.Proxy = nil
	}
	return &http.Client{Transport: transport, Timeout: 15 * time.Minute, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme != "https" || len(via) >= 10 {
			return errors.New("invalid " + what + " redirect")
		}
		return nil
	}}
}
