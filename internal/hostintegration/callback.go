package hostintegration

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// ErrNoCallback means the URL names no loopback sign-in callback: it opens as
// an ordinary web page. Any other ParseCallbackIntent error describes a
// recognizable callback whose reply cannot be received.
var ErrNoCallback = errors.New("no loopback sign-in callback")

// CallbackIntent is the loopback OAuth redirect (RFC 8252 section 7.3) that an
// authorization URL asks the browser to use, or an explicit port named by
// `open-url --callback-port`. The host listens on IPv4 127.0.0.1:Port only.
type CallbackIntent struct {
	// Host is the registered redirect host, "127.0.0.1" or "localhost";
	// "127.0.0.1" when only the explicit port is known.
	Host string
	Port int
	// Path is the escaped redirect path; empty when only the port is known,
	// in which case the first otherwise eligible path is accepted.
	Path string
	// Fixed holds the query parameters the redirect URI itself carries.
	Fixed url.Values
	// State is the authorization request's single `state`, when it has one.
	State    string
	HasState bool
}

// Authority is the Host header the browser sends for the callback.
func (c CallbackIntent) Authority() string { return net.JoinHostPort(c.Host, strconv.Itoa(c.Port)) }

// ParseCallbackIntent reads an already opened authorization URL once.
// flagPort is the explicit callback port, or 0.
func ParseCallbackIntent(raw string, flagPort int) (CallbackIntent, error) {
	if err := ValidateURL(raw); err != nil {
		return CallbackIntent{}, err
	}
	if flagPort < 0 || flagPort > 65535 {
		return CallbackIntent{}, errors.New("callback port must be from 1 to 65535")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return CallbackIntent{}, err
	}
	query, queryErr := url.ParseQuery(u.RawQuery)
	redirects := query["redirect_uri"]
	var intent CallbackIntent
	switch {
	case len(redirects) == 0 && flagPort == 0:
		return CallbackIntent{}, ErrNoCallback
	case len(redirects) == 0:
		intent = CallbackIntent{Host: "127.0.0.1", Port: flagPort}
	case len(redirects) > 1:
		if !anyLoopback(redirects) && flagPort == 0 {
			return CallbackIntent{}, ErrNoCallback
		}
		return CallbackIntent{}, errors.New("the sign-in page names more than one redirect address")
	default:
		intent, err = parseRedirect(redirects[0])
		if errors.Is(err, ErrNoCallback) && flagPort != 0 {
			return CallbackIntent{}, errors.New("the sign-in page redirects elsewhere than the requested callback port")
		}
		if err != nil {
			return CallbackIntent{}, err
		}
		if flagPort != 0 && flagPort != intent.Port {
			return CallbackIntent{}, fmt.Errorf("the requested callback port %d differs from the sign-in page's port %d", flagPort, intent.Port)
		}
	}
	if queryErr != nil {
		return CallbackIntent{}, errors.New("the sign-in address has a malformed query")
	}
	switch states := query["state"]; {
	case len(states) > 1:
		return CallbackIntent{}, errors.New("the sign-in address repeats its state")
	case len(states) == 1 && states[0] == "":
		return CallbackIntent{}, errors.New("the sign-in address has an empty state")
	case len(states) == 1:
		intent.State, intent.HasState = states[0], true
	}
	return intent, nil
}

func anyLoopback(values []string) bool {
	for _, v := range values {
		if u, err := url.Parse(v); err == nil && loopbackHost(u.Hostname()) {
			return true
		}
	}
	return false
}

// loopbackHost recognizes a loopback redirect, including forms this feature
// declines (other 127/8 addresses and IPv6), so they are explained rather than
// opened as an ordinary page whose reply silently lands on the host.
func loopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func parseRedirect(value string) (CallbackIntent, error) {
	u, err := url.Parse(value)
	if err != nil || !loopbackHost(u.Hostname()) {
		return CallbackIntent{}, ErrNoCallback
	}
	host := u.Hostname()
	switch {
	case u.Scheme != "http":
		return CallbackIntent{}, errors.New("the sign-in reply address must use http")
	case u.User != nil || u.Opaque != "":
		return CallbackIntent{}, errors.New("the sign-in reply address carries credentials or is not a plain URL")
	case u.Fragment != "" || strings.Contains(value, "#"):
		return CallbackIntent{}, errors.New("the sign-in reply address has a fragment")
	case host != "127.0.0.1" && host != "localhost":
		return CallbackIntent{}, fmt.Errorf("only 127.0.0.1 and localhost replies can be received, not %s", host)
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil || u.Port() != strconv.Itoa(port) || port < 1 || port > 65535 {
		return CallbackIntent{}, errors.New("the sign-in reply address has no explicit port")
	}
	fixed, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return CallbackIntent{}, errors.New("the sign-in reply address has a malformed query")
	}
	path := u.EscapedPath()
	if path == "" {
		path = "/"
	}
	return CallbackIntent{Host: host, Port: port, Path: path, Fixed: fixed}, nil
}

// MatchCallback reports why a browser request is not the expected callback,
// or nil. Only a match may claim the one reply; a mismatch sends nothing to
// the box and leaves the listener waiting.
func MatchCallback(r *http.Request, intent CallbackIntent) error {
	switch {
	case r.Method != http.MethodGet:
		return errors.New("not a GET request")
	case !strings.HasPrefix(r.RequestURI, "/"):
		return errors.New("not an origin-form request")
	case r.ContentLength != 0 || len(r.TransferEncoding) != 0 || r.Header.Get("Upgrade") != "":
		return errors.New("request carries a body or an upgrade")
	case !strings.EqualFold(r.Host, intent.Authority()):
		return errors.New("unexpected Host")
	case intent.Path != "" && r.URL.EscapedPath() != intent.Path:
		return errors.New("unexpected path")
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return errors.New("malformed query")
	}
	for key, want := range intent.Fixed {
		got := query[key]
		if len(got) != len(want) {
			return errors.New("missing fixed query parameter")
		}
		for i := range want {
			if got[i] != want[i] {
				return errors.New("different fixed query parameter")
			}
		}
	}
	codes, failures := len(query["code"]), len(query["error"])
	if codes+failures != 1 {
		return errors.New("not exactly one code or error")
	}
	if intent.HasState {
		states := query["state"]
		if len(states) != 1 || states[0] != intent.State {
			return errors.New("state does not belong to this sign-in")
		}
	}
	return nil
}

// CallbackResponseHeader keeps only what the browser needs to show the box's
// final page or follow its outward redirect, and makes that page inert.
func CallbackResponseHeader(status int, from http.Header) http.Header {
	h := http.Header{}
	if v := from.Values("Content-Type"); len(v) == 1 {
		h.Set("Content-Type", v[0])
	}
	if redirectStatus(status) {
		if v := from.Values("Location"); len(v) == 1 {
			h.Set("Location", v[0])
		}
	}
	h.Set("Cache-Control", "no-store")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "sandbox; default-src 'none'; style-src 'unsafe-inline'; img-src data:")
	return h
}

func redirectStatus(status int) bool {
	switch status {
	case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther, http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
		return true
	}
	return false
}
