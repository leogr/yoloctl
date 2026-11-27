//go:build smokeopener

package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
)

// A smoke-only build for the sign-in reply proof on macOS, where the host
// opener is the fixed /usr/bin/open. This build never runs a desktop
// program: it compares the URL with the driver's synthetic prefix in memory
// and appends only whether it matched, so no URL reaches the evidence.
func init() {
	smokeOpenerBuild = true
	openHostURL = smokeOpenURL
}

func smokeOpenURL(_ context.Context, url string) error {
	prefix, path := os.Getenv("YOLOCTL_SMOKE_EXPECTED_URL_PREFIX"), os.Getenv("YOLOCTL_SMOKE_OPENED")
	if path == "" {
		return errors.New("smoke opener: YOLOCTL_SMOKE_OPENED is not set")
	}
	match := prefix != "" && strings.HasPrefix(url, prefix)
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, werr := fmt.Fprintf(f, "{\"match\":%t}\n", match)
	if err := errors.Join(werr, f.Close()); err != nil {
		return err
	}
	if !match {
		return errors.New("smoke opener: not the expected synthetic URL")
	}
	return nil
}
