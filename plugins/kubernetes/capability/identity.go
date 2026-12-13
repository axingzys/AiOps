package capability

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

var (
	crockfordEncoding  = base32.NewEncoding("0123456789ABCDEFGHJKMNPQRSTVWXYZ").WithPadding(base32.NoPadding)
	opaqueETagPattern  = regexp.MustCompile(`^[A-Za-z0-9_-]{16,128}$`)
	idempotencyPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{7,127}$`)
)

func NewUID() (string, error) {
	var value [16]byte
	milliseconds := uint64(time.Now().UTC().UnixMilli())
	value[0] = byte(milliseconds >> 40)
	value[1] = byte(milliseconds >> 32)
	value[2] = byte(milliseconds >> 24)
	value[3] = byte(milliseconds >> 16)
	value[4] = byte(milliseconds >> 8)
	value[5] = byte(milliseconds)
	if _, err := rand.Read(value[6:]); err != nil {
		return "", fmt.Errorf("generate uid entropy: %w", err)
	}
	return crockfordEncoding.EncodeToString(value[:]), nil
}

// DeterministicUID produces a stable ULID-shaped identifier for shadow-imported
// records. The timestamp preserves rough ordering while the namespace/source
// hash makes replay idempotent without exposing legacy primary keys.
func DeterministicUID(timestamp time.Time, namespace, source string) string {
	var value [16]byte
	milliseconds := uint64(timestamp.UTC().UnixMilli())
	value[0] = byte(milliseconds >> 40)
	value[1] = byte(milliseconds >> 32)
	value[2] = byte(milliseconds >> 24)
	value[3] = byte(milliseconds >> 16)
	value[4] = byte(milliseconds >> 8)
	value[5] = byte(milliseconds)
	digest := sha256.Sum256([]byte(namespace + "\x00" + source))
	copy(value[6:], digest[:10])
	return crockfordEncoding.EncodeToString(value[:])
}

func ETag(uid string, generation uint64, updatedAt time.Time) string {
	hasher := sha256.New()
	hasher.Write([]byte(uid))
	var generationBytes [8]byte
	binary.BigEndian.PutUint64(generationBytes[:], generation)
	hasher.Write(generationBytes[:])
	hasher.Write([]byte(updatedAt.UTC().Format(time.RFC3339Nano)))
	return base64.RawURLEncoding.EncodeToString(hasher.Sum(nil))
}

func ParseIfMatch(header string) (string, error) {
	header = strings.TrimSpace(header)
	if len(header) < 3 || header[0] != '"' || header[len(header)-1] != '"' {
		return "", errors.New("etag must be one quoted opaque token")
	}
	token := header[1 : len(header)-1]
	if strings.Contains(token, `"`) || !opaqueETagPattern.MatchString(token) {
		return "", errors.New("etag contains invalid characters")
	}
	return token, nil
}

func QuoteETag(token string) (string, error) {
	if !opaqueETagPattern.MatchString(token) {
		return "", errors.New("invalid opaque etag")
	}
	return `"` + token + `"`, nil
}

func ValidateIdempotencyKey(value string) error {
	if !idempotencyPattern.MatchString(strings.TrimSpace(value)) {
		return errors.New("idempotency key must be 8-128 safe characters")
	}
	return nil
}

func RequestHash(value interface{}) (string, error) {
	encoded, err := json.Marshal(value)
	if err != nil {
		return "", fmt.Errorf("canonical request json: %w", err)
	}
	digest := sha256.Sum256(encoded)
	return hex.EncodeToString(digest[:]), nil
}
