package blob

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"strings"
	"time"

	"mission.local/prototype/internal/ports/bus"
)

const PresignTTL = 15 * time.Minute

// Store keeps attachment bytes by their SHA-256. Put is idempotent; Path is a
// local file holding the bytes.
type Store interface {
	Put(ctx context.Context, sha string, data []byte) error
	Path(ctx context.Context, sha string) (string, error)
}

type Bucket interface {
	Put(ctx context.Context, sha string, data []byte) error
	Get(ctx context.Context, sha string) ([]byte, error)
	Size(ctx context.Context, sha string) (int64, error)
	Presign(method, sha string, ttl time.Duration) (string, http.Header, error)
}

func ValidSHA(sha string) bool {
	return len(sha) == 64 && strings.Trim(sha, "0123456789abcdef") == ""
}

func Sum(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func Check(sha string, data []byte) error {
	if !ValidSHA(sha) {
		return fmt.Errorf("%w: blob %q is not a SHA-256", bus.ErrInvalid, sha)
	}
	if data != nil && Sum(data) != sha {
		return fmt.Errorf("%w: blob bytes do not hash to %s", bus.ErrInvalid, sha)
	}
	return nil
}

func Uploaded(ctx context.Context, bucket Bucket, files []bus.Attachment) ([]bus.Attachment, error) {
	if bucket == nil {
		return nil, fmt.Errorf("%w: no bucket is configured", bus.ErrInvalid)
	}
	if len(files) > bus.MaxAttachments {
		return nil, fmt.Errorf("%w: %d attachments; a message carries at most %d", bus.ErrInvalid, len(files), bus.MaxAttachments)
	}
	stored := make([]bus.Attachment, 0, len(files))
	for _, f := range files {
		named, err := bus.PrepareAttachments([]bus.AttachmentInput{{Name: f.Name, ContentType: f.ContentType}})
		if err != nil {
			return nil, err
		}
		size, err := bucket.Size(ctx, f.SHA256)
		if err != nil {
			return nil, fmt.Errorf("%w: upload %s before posting it: %v", bus.ErrInvalid, f.Name, err)
		}
		if size > bus.MaxAttachmentSize {
			return nil, fmt.Errorf("%w: %s is %d bytes; the limit is %d", bus.ErrTooLarge, f.Name, size, bus.MaxAttachmentSize)
		}
		stored = append(stored, bus.Attachment{Name: f.Name, ContentType: named[0].ContentType, Size: size, SHA256: f.SHA256})
	}
	return stored, nil
}
