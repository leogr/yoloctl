package hostintegration

import (
	"bufio"
	"errors"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
)

// Shapes of the authorization URLs opened by `aws sso login` (AWS CLI v2) and
// `codex login` (CLI 0.172.0); values are synthetic.
const (
	awsURL   = "https://oidc.us-east-1.amazonaws.com/authorize?response_type=code&client_id=c1&redirect_uri=http%3A%2F%2F127.0.0.1%3A54321%2Foauth%2Fcallback&state=6d0f-aws&code_challenge_method=S256&scopes=sso%3Aaccount%3Aaccess&code_challenge=x"
	codexURL = "https://auth.openai.com/oauth/authorize?response_type=code&client_id=app_x&redirect_uri=http%3A%2F%2Flocalhost%3A1455%2Fauth%2Fcallback&scope=openid+profile+email+offline_access&code_challenge=x&code_challenge_method=S256&id_token_add_organizations=true&codex_cli_simplified_flow=true&state=s%2Fcodex&originator=codex_cli_rs"
)

func redirectURL(redirect string, extra string) string {
	return "https://idp.test/authorize?redirect_uri=" + url.QueryEscape(redirect) + extra
}

func TestParseCallbackIntent(t *testing.T) {
	for _, tc := range []struct {
		name string
		url  string
		flag int
		want CallbackIntent
	}{
		{"aws", awsURL, 0, CallbackIntent{Host: "127.0.0.1", Port: 54321, Path: "/oauth/callback", Fixed: url.Values{}, State: "6d0f-aws", HasState: true}},
		{"codex", codexURL, 0, CallbackIntent{Host: "localhost", Port: 1455, Path: "/auth/callback", Fixed: url.Values{}, State: "s/codex", HasState: true}},
		{"matching flag", awsURL, 54321, CallbackIntent{Host: "127.0.0.1", Port: 54321, Path: "/oauth/callback", Fixed: url.Values{}, State: "6d0f-aws", HasState: true}},
		{"short link with flag", "https://sho.rt/abc", 49152, CallbackIntent{Host: "127.0.0.1", Port: 49152}},
		{"fixed query and empty path", redirectURL("http://127.0.0.1:8080?client=x", ""), 0, CallbackIntent{Host: "127.0.0.1", Port: 8080, Path: "/", Fixed: url.Values{"client": {"x"}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseCallbackIntent(tc.url, tc.flag)
			if err != nil || !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %+v, %v; want %+v", got, err, tc.want)
			}
		})
	}
	if got, _ := ParseCallbackIntent(codexURL, 0); got.Authority() != "localhost:1455" {
		t.Fatalf("authority %q", got.Authority())
	}
}

func TestParseCallbackIntentOrdinaryPages(t *testing.T) {
	for _, value := range []string{
		"https://example.test/docs",
		redirectURL("https://app.example.test/callback", "&state=s"),
		"https://example.test/?a=%zz",
	} {
		if _, err := ParseCallbackIntent(value, 0); !errors.Is(err, ErrNoCallback) {
			t.Fatalf("%s: %v, want ErrNoCallback", value, err)
		}
	}
}

// Each is recognizable as a callback, so it must be explained, never opened
// as an ordinary page whose reply silently lands on the host.
func TestParseCallbackIntentRejectsUnreceivableCallbacks(t *testing.T) {
	for _, tc := range []struct {
		name, url string
		flag      int
	}{
		{"flag differs", awsURL, 1455},
		{"flag with outward redirect", redirectURL("https://app.example.test/cb", ""), 1455},
		{"duplicate redirect", awsURL + "&redirect_uri=" + url.QueryEscape("http://127.0.0.1:1/cb"), 0},
		{"no explicit port", redirectURL("http://127.0.0.1/cb", ""), 0},
		{"zero port", redirectURL("http://127.0.0.1:0/cb", ""), 0},
		{"https", redirectURL("https://127.0.0.1:8443/cb", ""), 0},
		{"fragment", redirectURL("http://127.0.0.1:8080/cb#x", ""), 0},
		{"credentials", redirectURL("http://u:p@127.0.0.1:8080/cb", ""), 0},
		{"ipv6 loopback", redirectURL("http://[::1]:8080/cb", ""), 0},
		{"other loopback address", redirectURL("http://127.0.0.2:8080/cb", ""), 0},
		{"malformed redirect query", redirectURL("http://127.0.0.1:8080/cb?a=%zz", ""), 0},
		{"malformed authorization query", redirectURL("http://127.0.0.1:8080/cb", "&b=%zz"), 0},
		{"empty state", redirectURL("http://127.0.0.1:8080/cb", "&state="), 0},
		{"repeated state", redirectURL("http://127.0.0.1:8080/cb", "&state=a&state=a"), 0},
		{"flag out of range", "https://sho.rt/abc", 65536},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ParseCallbackIntent(tc.url, tc.flag); err == nil || errors.Is(err, ErrNoCallback) {
				t.Fatalf("got %v, want an explanation", err)
			}
		})
	}
	if _, err := ParseCallbackIntent("ftp://example.test/", 0); err == nil || errors.Is(err, ErrNoCallback) {
		t.Fatalf("invalid URL: %v", err)
	}
}

func callbackRequest(t *testing.T, raw string) *http.Request {
	t.Helper()
	r, err := http.ReadRequest(bufio.NewReader(strings.NewReader(raw)))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestMatchCallback(t *testing.T) {
	aws, err := ParseCallbackIntent(awsURL, 0)
	if err != nil {
		t.Fatal(err)
	}
	get := func(target, host string) string { return "GET " + target + " HTTP/1.1\r\nHost: " + host + "\r\n\r\n" }
	const host = "127.0.0.1:54321"
	for _, ok := range []string{
		get("/oauth/callback?code=c&state=6d0f-aws", host),
		get("/oauth/callback?state=6d0f-aws&error=access_denied", host),
	} {
		if err := MatchCallback(callbackRequest(t, ok), aws); err != nil {
			t.Fatalf("%q: %v", ok, err)
		}
	}
	for name, bad := range map[string]string{
		"missing state":   get("/oauth/callback?code=c", host),
		"other state":     get("/oauth/callback?code=c&state=late-sign-in", host),
		"duplicate state": get("/oauth/callback?code=c&state=6d0f-aws&state=6d0f-aws", host),
		"other error":     get("/oauth/callback?error=access_denied&state=late-sign-in", host),
		"malformed":       get("/oauth/callback?code=c&state=6d0f-aws&x=%zz", host),
		"path":            get("/other?code=c&state=6d0f-aws", host),
		"host":            get("/oauth/callback?code=c&state=6d0f-aws", "localhost:54321"),
		"absolute form":   get("http://127.0.0.1:54321/oauth/callback?code=c&state=6d0f-aws", host),
		"code and error":  get("/oauth/callback?code=c&error=e&state=6d0f-aws", host),
		"neither":         get("/oauth/callback?state=6d0f-aws", host),
		"two codes":       get("/oauth/callback?code=c&code=d&state=6d0f-aws", host),
		"post":            "POST /oauth/callback?code=c&state=6d0f-aws HTTP/1.1\r\nHost: " + host + "\r\nContent-Length: 1\r\n\r\nx",
		"upgrade":         "GET /oauth/callback?code=c&state=6d0f-aws HTTP/1.1\r\nHost: " + host + "\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n",
	} {
		if err := MatchCallback(callbackRequest(t, bad), aws); err == nil {
			t.Fatalf("%s accepted", name)
		}
	}

	// The expected state is compared after decoding both sides once.
	codex, _ := ParseCallbackIntent(codexURL, 0)
	if err := MatchCallback(callbackRequest(t, get("/auth/callback?code=c&state=s%2Fcodex", "localhost:1455")), codex); err != nil {
		t.Fatal(err)
	}

	fixed, _ := ParseCallbackIntent(redirectURL("http://127.0.0.1:8080/cb?client=x", ""), 0)
	if err := MatchCallback(callbackRequest(t, get("/cb?code=c", "127.0.0.1:8080")), fixed); err == nil {
		t.Fatal("missing fixed parameter accepted")
	}
	if err := MatchCallback(callbackRequest(t, get("/cb?client=x&code=c&state=any", "127.0.0.1:8080")), fixed); err != nil {
		t.Fatalf("no visible state: %v", err)
	}

	// An explicit port with an unknown path accepts the first eligible path.
	short, _ := ParseCallbackIntent("https://sho.rt/abc", 49152)
	if err := MatchCallback(callbackRequest(t, get("/anything?code=c", "127.0.0.1:49152")), short); err != nil {
		t.Fatal(err)
	}
}

func TestCallbackResponseHeader(t *testing.T) {
	from := http.Header{
		"Content-Type": {"text/html; charset=utf-8"},
		"Set-Cookie":   {"session=secret"},
		"Location":     {"https://idp.test/done"},
		"Refresh":      {"0; url=https://elsewhere.test/"},
	}
	page := CallbackResponseHeader(http.StatusOK, from)
	if page.Get("Content-Type") != "text/html; charset=utf-8" || page.Get("Set-Cookie") != "" || page.Get("Location") != "" ||
		page.Get("Refresh") != "" || page.Get("Cache-Control") != "no-store" || page.Get("Referrer-Policy") != "no-referrer" ||
		!strings.HasPrefix(page.Get("Content-Security-Policy"), "sandbox;") {
		t.Fatalf("page header %v", page)
	}
	if redirect := CallbackResponseHeader(http.StatusFound, from); redirect.Get("Location") != "https://idp.test/done" || redirect.Get("Set-Cookie") != "" {
		t.Fatalf("redirect header %v", redirect)
	}
}
