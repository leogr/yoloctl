package spacearchive

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"strings"
	"testing"
)

func TestArchiveHostPart(t *testing.T) {
	disk, boot := fixture(t)
	source := stateFile(t)
	if err := WriteState(t.Context(), source, disk, boot); err != nil {
		t.Fatal(err)
	}
	host := stateFile(t)
	const definitions = "host definitions tar fixture"
	if _, err := host.WriteString(definitions); err != nil {
		t.Fatal(err)
	}
	var encoded bytes.Buffer
	if err := WriteWithHost(t.Context(), &encoded, *boot, source, host); err != nil {
		t.Fatal(err)
	}
	target := stateFile(t)
	hostTarget := stateFile(t)
	manifest, bundle, err := ReadWithHost(t.Context(), bytes.NewReader(encoded.Bytes()), target, hostTarget)
	if err != nil {
		t.Fatal(err)
	}
	if manifest.Version != 2 || manifest.HostDefinitions == nil || bundle.Settings.DefaultAccount != "trial" {
		t.Fatalf("wrong archive parts: version %d, account %q", manifest.Version, bundle.Settings.DefaultAccount)
	}
	if raw, err := io.ReadAll(hostTarget); err != nil || string(raw) != definitions {
		t.Fatalf("wrong host bytes: %q, %v", raw, err)
	}
	wantNative, err := os.ReadFile(source.Name())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := target.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	if raw, err := io.ReadAll(target); err != nil || !bytes.Equal(raw, wantNative) {
		t.Fatalf("native payload changed: %v", err)
	}

	gz, err := gzip.NewReader(bytes.NewReader(encoded.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = gz.Close() }()
	reader := tar.NewReader(gz)
	var corrupted bytes.Buffer
	wrapper := gzip.NewWriter(&corrupted)
	writer := tar.NewWriter(wrapper)
	for {
		h, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(reader)
		if err != nil {
			t.Fatal(err)
		}
		if h.Name == "host-definitions.tar" {
			data[0] ^= 1
		}
		if err := writer.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if _, err := writer.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := wrapper.Close(); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ReadWithHost(t.Context(), &corrupted, stateFile(t), stateFile(t)); err == nil || !strings.Contains(err.Error(), "host definitions checksum") {
		t.Fatalf("wanted host checksum refusal, got %v", err)
	}
}
