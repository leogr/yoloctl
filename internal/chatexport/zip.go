package chatexport

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/leogr/yoloctl/internal/atomicfile"
	"github.com/leogr/yoloctl/internal/chatstream"
)

// FetchArtifact returns verified attachment bytes. A nil slice and nil error
// omit the attachment. A non-nil empty slice represents a stored empty file.
type FetchArtifact func(ctx context.Context, msg chatstream.Message, artifact chatstream.Artifact) ([]byte, error)

// WriteZIP stages one complete channel beside its target. Only the completed
// ZIP is published, by link unless force explicitly allows replacement.
func WriteZIP(ctx context.Context, target string, force bool, format string, meta Meta, messages []chatstream.Message, fetch FetchArtifact) (int, error) {
	f, err := os.CreateTemp(filepath.Dir(target), ".chat-export-*")
	if err != nil {
		return 0, err
	}
	defer func() {
		_ = f.Close()
		_ = os.Remove(f.Name())
	}()
	if err := f.Chmod(0o600); err != nil {
		return 0, err
	}
	saved, err := writeArchive(ctx, f, format, meta, messages, fetch)
	if err != nil {
		return saved, err
	}
	if err := f.Sync(); err != nil {
		return saved, err
	}
	if err := f.Close(); err != nil {
		return saved, err
	}
	if err := ctx.Err(); err != nil {
		return saved, err
	}
	if force {
		err = os.Rename(f.Name(), target)
	} else {
		err = os.Link(f.Name(), target)
		if errors.Is(err, os.ErrExist) {
			return saved, fmt.Errorf("%s appeared during the export; it was not replaced", target)
		}
		if err == nil {
			err = os.Remove(f.Name())
			if err != nil {
				return saved, fmt.Errorf("ZIP published, but staging file cleanup failed: %w", err)
			}
		}
	}
	if err != nil {
		return saved, err
	}
	if err := atomicfile.SyncDir(filepath.Dir(target)); err != nil {
		return saved, &atomicfile.CommitError{Err: err}
	}
	return saved, nil
}

func writeArchive(ctx context.Context, out io.Writer, format string, meta Meta, messages []chatstream.Message, fetch FetchArtifact) (int, error) {
	writer := zip.NewWriter(out)
	meta.files = make(map[chatstream.Artifact]string)
	byID := make(map[string]chatstream.Artifact)
	for _, message := range messages {
		add := func(artifact chatstream.Artifact) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			if old, exists := byID[artifact.ID]; exists {
				if old != artifact {
					return fmt.Errorf("attachment %s has conflicting metadata", artifact.ID)
				}
				return nil
			}
			byID[artifact.ID] = artifact
			path, err := writeArchiveFile(ctx, writer, message, artifact, fetch)
			if err != nil {
				return err
			}
			if path != "" {
				meta.files[artifact] = path
			}
			return nil
		}
		if message.Artifact != nil {
			if err := add(*message.Artifact); err != nil {
				return len(meta.files), err
			}
		}
		for _, attachment := range message.Attachments {
			if err := add(attachment.Artifact); err != nil {
				return len(meta.files), err
			}
		}
	}
	name := "transcript.txt"
	if format == FormatJSONL {
		name = "transcript.jsonl"
	}
	transcript, err := writer.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate, Modified: meta.Exported.UTC()})
	if err != nil {
		return len(meta.files), err
	}
	if err := Write(transcript, format, meta, messages); err != nil {
		return len(meta.files), err
	}
	return len(meta.files), writer.Close()
}

func writeArchiveFile(ctx context.Context, writer *zip.Writer, message chatstream.Message, artifact chatstream.Artifact, fetch FetchArtifact) (string, error) {
	if !chatstream.ValidArtifactID(artifact.ID) || !chatstream.ValidArtifactName(artifact.Name) {
		return "", errors.New("invalid attachment ID or filename")
	}
	data, err := fetch(ctx, message, artifact)
	if err != nil {
		return "", fmt.Errorf("%s: %w", artifact.Name, err)
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if data == nil {
		return "", nil
	}
	digest := sha256.Sum256(data)
	if int64(len(data)) != artifact.Bytes || hex.EncodeToString(digest[:]) != artifact.SHA256 {
		return "", fmt.Errorf("%s did not match its recorded size or SHA-256", artifact.Name)
	}
	name := "attachments/" + artifact.ID + "-" + artifact.Name
	entry, err := writer.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate, Modified: message.Time.UTC()})
	if err != nil {
		return "", err
	}
	if _, err := entry.Write(data); err != nil {
		return "", err
	}
	return name, nil
}
