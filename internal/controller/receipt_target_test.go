package controller

import (
	"context"
	"io"
	"testing"
)

func TestRequestTargetIsOnlyTheNamedBox(t *testing.T) {
	for _, c := range []struct {
		method string
		args   []string
		want   string
	}{
		{"box.start", []string{"web"}, "web"},
		{"box.stop", []string{"web"}, "web"},
		{"box.restart", []string{"web"}, "web"},
		{"box.recreate", []string{"web"}, "web"},
		{"box.destroy", []string{"web"}, "web"},
		{"box.exec", []string{"web", "cat", "/run/secret"}, "web"},
		{"box.start", []string{"../x"}, ""},
		{"box.start", []string{"web", "extra"}, ""},
		{"box.start", nil, ""},
		{"box.create", []string{"web"}, ""},
		{"chat.channel.add", []string{"web"}, ""},
		{"image.build", []string{"web"}, ""},
	} {
		req := request(c.method)
		req.Args = c.args
		if got := RequestTarget(req); got != c.want {
			t.Errorf("%s %q: %q, want %q", c.method, c.args, got, c.want)
		}
	}
}

func TestAdmissionStoresTheTarget(t *testing.T) {
	s := storeServer(t)
	s.Execute = func(ctx context.Context, _ Principal, _ Request, streams Streams) (int, error) {
		return 0, streams.BeginEffects(ctx, scopeIntent(writes(box("web"))))
	}
	req := request("box.start")
	req.Args = []string{"web"}
	if err := invoke(t, s, req, nil, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	r, err := s.Receipts.Read(req.ID)
	if err != nil || r.Target != "web" {
		t.Fatalf("%+v %v", r, err)
	}
}
