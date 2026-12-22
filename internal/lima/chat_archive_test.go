package lima

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/leogr/yoloctl/internal/aircrelease"
)

// A damaged cached archive is downloaded again. Only a verified download
// takes its place, and that one is used without the network afterwards.
func TestDamagedChatArchiveIsReplacedByAVerifiedDownload(t *testing.T) {
	good := []byte("the pinned archive")
	var requests atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		body := good
		if requests.Add(1) == 1 {
			body = []byte("a wrong download")
		}
		_, _ = w.Write(body)
	}))
	defer server.Close()
	old := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = old })
	http.DefaultTransport = server.Client().Transport

	sum := sha256.Sum256(good)
	asset := aircrelease.Asset{URL: server.URL, SHA256: hex.EncodeToString(sum[:])}
	dir := t.TempDir()
	path := filepath.Join(dir, asset.SHA256+".tar.gz")
	damaged := []byte("damaged")
	if err := os.WriteFile(path, damaged, 0o600); err != nil {
		t.Fatal(err)
	}

	if f, err := cachedChatArchive(t.Context(), dir, asset); err == nil {
		_ = f.Close()
		t.Fatal("a download with a wrong digest was accepted")
	}
	if raw, err := os.ReadFile(path); err != nil || !bytes.Equal(raw, damaged) || requests.Load() != 1 {
		t.Fatalf("after a wrong download: %q, %v, %d requests", raw, err, requests.Load())
	}

	for range 2 {
		f, err := cachedChatArchive(t.Context(), dir, asset)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := io.ReadAll(f)
		_ = f.Close()
		if err != nil || !bytes.Equal(raw, good) {
			t.Fatalf("archive %q, %v", raw, err)
		}
	}
	if raw, err := os.ReadFile(path); err != nil || !bytes.Equal(raw, good) || requests.Load() != 2 {
		t.Fatalf("cached archive %q, %v, %d requests", raw, err, requests.Load())
	}
}

// yoloctl did not put anything but a regular file there, so it stays.
func TestChatArchiveKeepsAFolderInItsPlace(t *testing.T) {
	asset := aircrelease.Asset{URL: "https://invalid.invalid/", SHA256: "digest"}
	dir := t.TempDir()
	path := filepath.Join(dir, "digest.tar.gz")
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if f, err := cachedChatArchive(t.Context(), dir, asset); err == nil {
		_ = f.Close()
		t.Fatal("a folder was accepted as the archive")
	}
	if info, err := os.Stat(path); err != nil || !info.IsDir() {
		t.Fatalf("folder: %v, %v", info, err)
	}
}
