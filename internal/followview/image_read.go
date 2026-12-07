package followview

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/leogr/yoloctl/internal/chatimage"
)

// imageBytes is the most a picture may be, as chat's previews allow.
const imageBytes = chatimage.MaxArtifactBytes

// imageTooLargeText is how both readers refuse a picture over imageBytes;
// the guest reader (guest.go) says the same.
const imageTooLargeText = "the picture is larger than 4 MiB"

// errImageTooLarge refuses a picture over imageBytes. It is a
// chatimage.ErrTooLarge, so the image hosts answer "too large".
var errImageTooLarge error = tooLargeError{}

type tooLargeError struct{}

func (tooLargeError) Error() string { return imageTooLargeText }
func (tooLargeError) Unwrap() error { return chatimage.ErrTooLarge }

// ReadImage reads a picture a document links to, through the same bounded
// open as a linked file: no symlink component, a regular file, inside the
// navigation root. It reads at most one byte more than a picture may be.
func (r HostReader) ReadImage(ctx context.Context, path string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f, err := openBounded(path, r.Root)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, imageBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > imageBytes {
		return nil, errImageTooLarge
	}
	return data, nil
}

// imageReplyBytes bounds read-image's reply: the picture in base64 and the
// JSON around it.
const imageReplyBytes = (imageBytes+2)/3*4 + 4096

// ReadImage reads a picture through the VM reader: the space's grants and
// the navigation root are checked again for this read, and the reader opens
// it with no symlink component. The read follows ctx (the preview job's
// context and fail-safe), not the poll's short limit.
func (r VMReader) ReadImage(ctx context.Context, path string) ([]byte, error) {
	result, access, err := r.call(ctx, guestRequest{Op: "read-image", Path: path}, imageReplyBytes)
	if err != nil {
		if strings.HasPrefix(err.Error(), imageTooLargeText) {
			return nil, errImageTooLarge // the guest's refusal, with its remedy
		}
		return nil, err
	}
	data, err := base64.StdEncoding.DecodeString(result.Image)
	if err != nil {
		return nil, withRemedy(ctx, fmt.Errorf("VM file reader picture: %w", err), access)
	}
	sum := sha256.Sum256(data)
	if int64(len(data)) != result.Size || hex.EncodeToString(sum[:]) != result.Hash {
		return nil, withRemedy(ctx, errors.New("VM file reader picture: size or hash mismatch"), access)
	}
	if len(data) > imageBytes {
		return nil, withRemedy(ctx, errImageTooLarge, access)
	}
	return data, nil
}
