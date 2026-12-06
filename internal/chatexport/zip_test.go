package chatexport

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/leogr/yoloctl/internal/chatstream"
)

func archiveFixture(id, name, data string) chatstream.Artifact {
	return chatstream.Artifact{ID: id, Name: name, Bytes: int64(len(data)), SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(data)))}
}

func openArchive(t *testing.T, target string, times map[string]time.Time) map[string]string {
	t.Helper()
	reader, err := zip.OpenReader(target)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reader.Close() })
	result := make(map[string]string)
	for _, member := range reader.File {
		if want, ok := times[member.Name]; !ok || !member.Modified.Equal(want) {
			t.Fatalf("%s modified at %v, want %v", member.Name, member.Modified, want)
		}
		r, err := member.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(r)
		if closeErr := r.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			t.Fatal(err)
		}
		if _, exists := result[member.Name]; exists {
			t.Fatalf("duplicate member %q", member.Name)
		}
		result[member.Name] = string(data)
	}
	return result
}

func TestWriteZIPPreservesAttachmentIdentityAndTranscript(t *testing.T) {
	standalone := archiveFixture("33dbbb8b-26ae-4ba2-8b18-5082d1d002ed", "same.png", "picture")
	inline := archiveFixture("33dbbb8b-26ae-4ba2-8b18-5082d1d002ee", "same.png", "")
	expired := archiveFixture("33dbbb8b-26ae-4ba2-8b18-5082d1d002ef", "gone.png", "gone")
	messages := []chatstream.Message{
		{ID: "one", Text: "announced", Time: at("12:00:01"), Artifact: &standalone},
		{ID: "two", Time: at("12:00:02"), Text: "é [Image #1] [Image #2]", Attachments: []chatstream.Attachment{
			{Artifact: expired, At: len("é ")}, {Artifact: inline, At: len("é [Image #1] ")},
		}},
		{ID: "three", Nick: "sam", Text: "original announcement", Artifact: &expired},
		{ID: "four", Text: "literal [Image #1]", ReplyTo: "three"},
	}
	pathA := "attachments/" + standalone.ID + "-same.png"
	pathB := "attachments/" + inline.ID + "-same.png"
	for _, format := range []string{FormatText, FormatJSONL} {
		t.Run(format, func(t *testing.T) {
			target := filepath.Join(t.TempDir(), "channel.zip")
			var calls []string
			exported := at("13:00:00")
			saved, err := WriteZIP(t.Context(), target, false, format, Meta{Received: messages, Exported: exported}, messages,
				func(_ context.Context, msg chatstream.Message, artifact chatstream.Artifact) ([]byte, error) {
					calls = append(calls, msg.ID+"/"+artifact.ID)
					switch artifact {
					case standalone:
						return []byte("picture"), nil
					case inline:
						return []byte{}, nil
					case expired:
						return nil, nil
					}
					t.Fatalf("unexpected attachment %+v", artifact)
					return nil, nil
				})
			if err != nil || saved != 2 {
				t.Fatalf("saved %d, error %v", saved, err)
			}
			if got := strings.Join(calls, ","); got != "one/"+standalone.ID+",two/"+expired.ID+",two/"+inline.ID {
				t.Fatalf("fetches %s", got)
			}
			info, err := os.Stat(target)
			if err != nil || info.Mode().Perm() != 0o600 {
				t.Fatalf("mode %v, error %v", info, err)
			}
			transcript := "transcript.txt"
			if format == FormatJSONL {
				transcript = "transcript.jsonl"
			}
			files := openArchive(t, target, map[string]time.Time{
				pathA: messages[0].Time, pathB: messages[1].Time, transcript: exported,
			})
			empty, ok := files[pathB]
			if len(files) != 3 || files[pathA] != "picture" || !ok || empty != "" {
				t.Fatalf("files %+v", files)
			}
			text := files[transcript]
			if strings.Contains(text, expired.Name) || strings.Contains(text, "unavailable") {
				t.Fatalf("expired file was rendered in %q", text)
			}
			if format == FormatText {
				for _, want := range []string{pathA, "é [Image #1] [file same.png, 0 B — " + pathB + "]", ": original announcement", `(reply to sam: "original announcement") literal [Image #1]`} {
					if !strings.Contains(text, want) {
						t.Errorf("missing %q in %q", want, text)
					}
				}
				return
			}
			lines := strings.Split(strings.TrimSuffix(files["transcript.jsonl"], "\n"), "\n")
			if len(lines) != len(messages) {
				t.Fatalf("JSONL %q", lines)
			}
			var first, second, third jsonMessage
			for i, out := range []*jsonMessage{&first, &second, &third} {
				if err := json.Unmarshal([]byte(lines[i]), out); err != nil {
					t.Fatal(err)
				}
			}
			if first.Artifact == nil || first.Artifact.Path != pathA || second.Text != messages[1].Text || len(second.Attachments) != 1 ||
				second.Attachments[0].Path != pathB || second.Attachments[0].At != messages[1].Attachments[1].At ||
				third.Text != messages[2].Text || third.Artifact != nil {
				t.Fatalf("archive records %s; %s; %s", lines[0], lines[1], lines[2])
			}
		})
	}
}

func TestWriteZIPFailedChannelKeepsPreviousFile(t *testing.T) {
	artifact := archiveFixture("33dbbb8b-26ae-4ba2-8b18-5082d1d002ed", "same.png", "picture")
	for _, mode := range []string{"canceled", "failed read", "hash mismatch", "late collision"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			target := filepath.Join(dir, "channel.zip")
			writeOld := func() {
				if err := os.WriteFile(target, []byte("earlier export"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			force := mode != "late collision"
			if force {
				writeOld()
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			_, err := WriteZIP(ctx, target, force, FormatText, Meta{}, []chatstream.Message{{Artifact: &artifact}},
				func(context.Context, chatstream.Message, chatstream.Artifact) ([]byte, error) {
					switch mode {
					case "canceled":
						cancel()
					case "failed read":
						return nil, io.ErrUnexpectedEOF
					case "hash mismatch":
						return []byte("bad"), nil
					case "late collision":
						writeOld()
					}
					return []byte("picture"), nil
				})
			if err == nil || mode == "canceled" && !errors.Is(err, context.Canceled) ||
				mode == "late collision" && !strings.Contains(err.Error(), "appeared during the export; it was not replaced") {
				t.Fatalf("error %v", err)
			}
			data, err := os.ReadFile(target)
			if err != nil || string(data) != "earlier export" {
				t.Fatalf("previous file: %q, error %v", data, err)
			}
			entries, err := os.ReadDir(dir)
			if err != nil || len(entries) != 1 {
				t.Fatalf("staging cleanup: %v, error %v", entries, err)
			}
		})
	}
}
