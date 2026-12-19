// Package blobstore defines the unified object storage provider interface used by
// attachments, portable checkpoints, and Captain Drive (TON-221).
//
// Two drivers implement Store:
//   - LocalFS ("local", default): atomic writes on the local filesystem.
//   - S3Store ("s3"): S3-compatible object storage covering Cloudflare R2, AWS S3,
//     and other S3-compatible endpoints (streaming multipart uploads, range reads,
//     short-lived presigned GET URLs, and immutable caching for content-addressed keys).
package blobstore

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"
)

// Storage driver identifiers returned by Store.Kind().
const (
	DriverLocal = "local"
	DriverS3    = "s3"
)

// ImmutableCacheControl is the default Cache-Control applied to content-addressed objects.
// "private" keeps authenticated workspace data out of shared caches while allowing per-user
// clients to cache immutable sha256-addressed bytes for a year.
const ImmutableCacheControl = "private, max-age=31536000, immutable"

// Presigned GET TTL bounds.
const (
	DefaultPresignTTL = 5 * time.Minute
	MaxPresignTTL     = 1 * time.Hour
)

// Sentinel errors returned by Store implementations and helpers.
var (
	// ErrNotFound is returned when an object key does not exist.
	ErrNotFound = errors.New("blob not found")
	// ErrInvalidKey is returned when a key or prefix is malformed or attempts path traversal.
	ErrInvalidKey = errors.New("invalid blob key")
	// ErrInvalidRange is returned when a byte range cannot be satisfied (HTTP 416).
	ErrInvalidRange = errors.New("invalid byte range")
	// ErrTooLarge is returned by PutContentAddressed when a stream exceeds maxBytes.
	ErrTooLarge = errors.New("blob exceeds size limit")
	// ErrPresignUnsupported is returned by drivers that do not support presigned URLs (LocalFS).
	ErrPresignUnsupported = errors.New("presigned URLs are not supported by this storage driver")
)

// Store is the unified object storage provider interface keyed by slash-separated object keys.
type Store interface {
	// Put streams r into key (creating or replacing the object) and returns the bytes written.
	// When key is content-addressed (IsContentAddressedKey) and no CacheControl option is set,
	// drivers default to ImmutableCacheControl.
	Put(ctx context.Context, key string, r io.Reader, opts ...PutOption) (size int64, err error)

	// Get opens key for reading. Returns ErrNotFound when the key does not exist.
	// LocalFS returns a ReadCloser that also implements io.ReadSeeker.
	Get(ctx context.Context, key string) (io.ReadCloser, error)

	// GetRange reads a byte slice of key. Returns ErrNotFound when absent or ErrInvalidRange
	// when rng cannot be satisfied for the object's size.
	GetRange(ctx context.Context, key string, rng ByteRange) (*RangeObject, error)

	// Head returns object metadata without transferring the body. Returns ErrNotFound when absent.
	Head(ctx context.Context, key string) (ObjectMeta, error)

	// Exists reports whether key is present in the store.
	Exists(ctx context.Context, key string) (bool, error)

	// Delete removes key. Deleting a missing key is idempotent and returns nil.
	Delete(ctx context.Context, key string) error

	// List returns logical keys starting with prefix (empty prefix lists all keys), sorted
	// lexicographically.
	List(ctx context.Context, prefix string) ([]string, error)

	// PresignGet returns a short-lived pre-authenticated GET URL for key when supported by the
	// driver (S3/R2). LocalFS returns ErrPresignUnsupported.
	PresignGet(ctx context.Context, key string, opts PresignOptions) (string, error)

	// Health verifies live connectivity / readiness of the storage backend.
	Health(ctx context.Context) HealthResult

	// Info returns safe, secret-free metadata describing the configured provider.
	Info() ProviderInfo

	// Kind returns the driver kind: "local" or "s3".
	Kind() string
}

// PutOptions holds optional metadata passed to Store.Put.
type PutOptions struct {
	ContentType   string
	CacheControl  string
	ContentLength int64 // > 0 when caller knows exact byte length; use HasContentLength for 0-byte objects
	HasLength     bool
	SHA256        string            // optional known lowercase hex sha256 digest
	Metadata      map[string]string // optional user metadata (keys lowercased on S3)
}

// PutOption configures a Store.Put call.
type PutOption func(*PutOptions)

// WithContentType sets the object's MIME Content-Type.
func WithContentType(contentType string) PutOption {
	return func(o *PutOptions) {
		o.ContentType = strings.TrimSpace(contentType)
	}
}

// WithCacheControl sets the object's Cache-Control header.
func WithCacheControl(cacheControl string) PutOption {
	return func(o *PutOptions) {
		o.CacheControl = strings.TrimSpace(cacheControl)
	}
}

// WithContentLength declares the exact byte length of the reader passed to Put.
func WithContentLength(n int64) PutOption {
	return func(o *PutOptions) {
		if n >= 0 {
			o.ContentLength = n
			o.HasLength = true
		}
	}
}

// WithSHA256 supplies a precomputed lowercase hex sha256 digest for the payload.
func WithSHA256(hexDigest string) PutOption {
	return func(o *PutOptions) {
		h := strings.ToLower(strings.TrimSpace(hexDigest))
		if isSHA256Hex(h) {
			o.SHA256 = h
		}
	}
}

// WithMetadata attaches small key/value user metadata to the object.
func WithMetadata(md map[string]string) PutOption {
	return func(o *PutOptions) {
		if len(md) == 0 {
			return
		}
		if o.Metadata == nil {
			o.Metadata = make(map[string]string, len(md))
		}
		for k, v := range md {
			clean := strings.ToLower(strings.TrimSpace(k))
			if clean != "" {
				o.Metadata[clean] = strings.TrimSpace(v)
			}
		}
	}
}

// ResolvePutOptions applies opts and fills defaults (including ImmutableCacheControl for
// content-addressed keys when no Cache-Control was explicitly provided).
func ResolvePutOptions(key string, opts ...PutOption) PutOptions {
	var o PutOptions
	for _, fn := range opts {
		if fn != nil {
			fn(&o)
		}
	}
	if o.ContentType == "" {
		o.ContentType = "application/octet-stream"
	}
	if o.CacheControl == "" && IsContentAddressedKey(key) {
		o.CacheControl = ImmutableCacheControl
	}
	return o
}

// ObjectMeta describes a stored object without its body.
type ObjectMeta struct {
	Key          string            `json:"key"`
	Size         int64             `json:"size"`
	ContentType  string            `json:"contentType,omitempty"`
	CacheControl string            `json:"cacheControl,omitempty"`
	ETag         string            `json:"etag,omitempty"`
	LastModified time.Time         `json:"lastModified,omitempty"`
	Metadata     map[string]string `json:"metadata,omitempty"`
}

// ByteRange requests a byte slice of an object:
//   - Start >= 0, End >= Start: inclusive range [Start, End] ("bytes=Start-End")
//   - Start >= 0, End < 0:      open-ended range [Start, EOF) ("bytes=Start-")
//   - Start < 0:                suffix range of last -Start bytes ("bytes=-N")
type ByteRange struct {
	Start int64
	End   int64
}

// RangeObject is the result of Store.GetRange.
type RangeObject struct {
	Body         io.ReadCloser
	Meta         ObjectMeta
	ContentRange string // RFC 9110 Content-Range header, e.g. "bytes 0-1023/4096"
	Length       int64  // exact number of bytes in Body
}

// PresignOptions configures a short-lived presigned GET URL.
type PresignOptions struct {
	TTL                time.Duration // default DefaultPresignTTL (5m), clamped to MaxPresignTTL (1h)
	ContentType        string        // optional response-content-type override
	ContentDisposition string        // optional response-content-disposition override
	CacheControl       string        // optional response-cache-control override
}

// EffectiveTTL returns the validated TTL clamped to [1s, MaxPresignTTL].
func (p PresignOptions) EffectiveTTL() time.Duration {
	ttl := p.TTL
	if ttl <= 0 {
		ttl = DefaultPresignTTL
	}
	if ttl < time.Second {
		ttl = time.Second
	}
	if ttl > MaxPresignTTL {
		ttl = MaxPresignTTL
	}
	return ttl
}

// ProviderInfo describes the active storage provider without exposing any credentials or secrets.
type ProviderInfo struct {
	Driver      string `json:"driver"`             // "local" | "s3"
	Provider    string `json:"provider"`           // "local" | "r2" | "s3" | "s3-compatible"
	Bucket      string `json:"bucket,omitempty"`   // S3/R2 bucket name
	Prefix      string `json:"prefix,omitempty"`   // configured S3 key prefix
	Endpoint    string `json:"endpoint,omitempty"` // sanitized endpoint URL (scheme + host only)
	Region      string `json:"region,omitempty"`   // configured S3 region
	Root        string `json:"root,omitempty"`     // local directory root (local driver only)
	Presignable bool   `json:"presignable"`        // true when PresignGet is supported
}

// HealthResult reports the outcome of a live storage health check.
type HealthResult struct {
	OK        bool         `json:"ok"`
	Info      ProviderInfo `json:"info"`
	LatencyMS int64        `json:"latencyMs"`
	Error     string       `json:"error,omitempty"`
	CheckedAt time.Time    `json:"checkedAt"`
}

// PutResult describes the outcome of PutContentAddressed.
type PutResult struct {
	Key          string // content-addressed key in Store
	SHA256       string // lowercase hex sha256 digest
	Size         int64  // exact byte length
	Deduplicated bool   // true when the object already existed and no upload PUT was needed
}

// ValidateKey normalizes and validates a slash-separated storage key.
// Rejects empty keys, backslashes, control characters, and "." / ".." traversal segments.
func ValidateKey(raw string) (string, error) {
	if raw == "" {
		return "", fmt.Errorf("%w: empty key", ErrInvalidKey)
	}
	if strings.ContainsRune(raw, '\\') {
		return "", fmt.Errorf("%w: backslash not allowed", ErrInvalidKey)
	}
	for _, r := range raw {
		if r < 0x20 || r == 0x7f {
			return "", fmt.Errorf("%w: control character not allowed", ErrInvalidKey)
		}
	}
	trimmed := strings.TrimPrefix(raw, "/")
	if trimmed == "" || strings.HasSuffix(trimmed, "/") {
		return "", fmt.Errorf("%w: %q", ErrInvalidKey, raw)
	}
	parts := strings.Split(trimmed, "/")
	for _, seg := range parts {
		if seg == "" || seg == "." || seg == ".." {
			return "", fmt.Errorf("%w: %q", ErrInvalidKey, raw)
		}
	}
	return strings.Join(parts, "/"), nil
}

// ValidatePrefix normalizes and validates a key prefix for List. Empty prefix is valid and
// returns "".
func ValidatePrefix(raw string) (string, error) {
	if raw == "" {
		return "", nil
	}
	if strings.ContainsRune(raw, '\\') {
		return "", fmt.Errorf("%w: backslash not allowed", ErrInvalidKey)
	}
	for _, r := range raw {
		if r < 0x20 || r == 0x7f {
			return "", fmt.Errorf("%w: control character not allowed", ErrInvalidKey)
		}
	}
	trailingSlash := strings.HasSuffix(raw, "/")
	trimmed := strings.Trim(raw, "/")
	if trimmed == "" {
		return "", nil
	}
	parts := strings.Split(trimmed, "/")
	for _, seg := range parts {
		if seg == "" || seg == "." || seg == ".." {
			return "", fmt.Errorf("%w: %q", ErrInvalidKey, raw)
		}
	}
	out := strings.Join(parts, "/")
	if trailingSlash {
		out += "/"
	}
	return out, nil
}

// BlobKey returns the content-addressed key for sha256 hex digest h: blobs/sha256/ab/cdef...
// Used by portable checkpoints and preserved for backwards compatibility.
func BlobKey(h string) string {
	return ContentKey("blobs", h)
}

// ContentKey returns a namespace-scoped content-addressed key:
//
//	<namespace>/sha256/<ab>/<rest>
//
// Examples:
//   - ContentKey("blobs", h)                  -> "blobs/sha256/ab/cdef..."
//   - ContentKey("attachments/"+wsID, h)      -> "attachments/<wsID>/sha256/ab/cdef..."
//   - ContentKey("drive/"+wsID, h)            -> "drive/<wsID>/sha256/ab/cdef..."
func ContentKey(namespace, sha256Hex string) string {
	ns := strings.Trim(strings.TrimSpace(namespace), "/")
	if ns == "" {
		ns = "blobs"
	}
	h := strings.ToLower(strings.TrimSpace(sha256Hex))
	if len(h) < 3 {
		return ns + "/sha256/" + h
	}
	return ns + "/sha256/" + h[:2] + "/" + h[2:]
}

// IsContentAddressedKey reports whether key matches the content-addressed layout
// "<namespace>/sha256/<2-hex>/<62-hex>".
func IsContentAddressedKey(key string) bool {
	_, ok := SHA256FromContentKey(key)
	return ok
}

// SHA256FromContentKey extracts the 64-character lowercase hex sha256 digest from a
// content-addressed key ("<namespace>/sha256/<2-hex>/<62-hex>").
func SHA256FromContentKey(key string) (string, bool) {
	trimmed := strings.Trim(key, "/")
	parts := strings.Split(trimmed, "/")
	if len(parts) < 4 {
		return "", false
	}
	n := len(parts)
	if parts[n-3] != "sha256" || len(parts[n-2]) != 2 || len(parts[n-1]) != 62 {
		return "", false
	}
	digest := parts[n-2] + parts[n-1]
	if !isSHA256Hex(digest) {
		return "", false
	}
	return digest, true
}

func isSHA256Hex(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

// PutContent stores b under BlobKey(sha256(b)) (skipping Put if already present) and returns
// the lowercase hex sha256 digest.
func PutContent(ctx context.Context, s Store, b []byte) (string, error) {
	sum := sha256.Sum256(b)
	h := hex.EncodeToString(sum[:])
	key := BlobKey(h)
	if ok, err := s.Exists(ctx, key); err == nil && ok {
		return h, nil
	}
	if _, err := s.Put(ctx, key, strings.NewReader(string(b)),
		WithContentLength(int64(len(b))),
		WithSHA256(h),
		WithCacheControl(ImmutableCacheControl),
	); err != nil {
		return "", err
	}
	return h, nil
}

// PutContentAddressed streams r through a temp file while hashing sha256 (constant RAM, safe
// for files up to 100+ MiB), enforces maxBytes when > 0 (returning ErrTooLarge if exceeded),
// deduplicates via Store.Exists before uploading, and writes content-addressed immutable objects
// under ContentKey(namespace, sha256).
func PutContentAddressed(
	ctx context.Context,
	s Store,
	namespace string,
	r io.Reader,
	maxBytes int64,
	opts ...PutOption,
) (PutResult, error) {
	tmp, err := os.CreateTemp("", "ton618-blob-*")
	if err != nil {
		return PutResult{}, fmt.Errorf("create blob spool: %w", err)
	}
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
	}()

	src := r
	if maxBytes > 0 {
		src = io.LimitReader(r, maxBytes+1)
	}
	hasher := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, hasher), src)
	if err != nil {
		return PutResult{}, err
	}
	if maxBytes > 0 && n > maxBytes {
		return PutResult{}, ErrTooLarge
	}

	digest := hex.EncodeToString(hasher.Sum(nil))
	key := ContentKey(namespace, digest)
	if _, err := ValidateKey(key); err != nil {
		return PutResult{}, err
	}

	if ok, err := s.Exists(ctx, key); err == nil && ok {
		return PutResult{
			Key:          key,
			SHA256:       digest,
			Size:         n,
			Deduplicated: true,
		}, nil
	}

	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return PutResult{}, fmt.Errorf("rewind blob spool: %w", err)
	}

	putOpts := make([]PutOption, 0, len(opts)+3)
	putOpts = append(putOpts, WithCacheControl(ImmutableCacheControl))
	putOpts = append(putOpts, opts...)
	putOpts = append(putOpts, WithContentLength(n), WithSHA256(digest))

	if _, err := s.Put(ctx, key, tmp, putOpts...); err != nil {
		return PutResult{}, err
	}
	return PutResult{
		Key:          key,
		SHA256:       digest,
		Size:         n,
		Deduplicated: false,
	}, nil
}

// ResolveRange resolves rng against an object of total byte size size into inclusive [start, end]
// bounds per RFC 9110 §14.1.2. Returns ErrInvalidRange when unsatisfiable.
func ResolveRange(rng ByteRange, size int64) (start, end int64, err error) {
	if size <= 0 {
		return 0, 0, ErrInvalidRange
	}
	if rng.Start < 0 {
		// Suffix range: last -rng.Start bytes.
		suffix := -rng.Start
		if suffix <= 0 {
			return 0, 0, ErrInvalidRange
		}
		if suffix >= size {
			return 0, size - 1, nil
		}
		return size - suffix, size - 1, nil
	}
	if rng.Start >= size {
		return 0, 0, ErrInvalidRange
	}
	start = rng.Start
	if rng.End < 0 || rng.End >= size {
		end = size - 1
	} else {
		end = rng.End
	}
	if end < start {
		return 0, 0, ErrInvalidRange
	}
	return start, end, nil
}

// FormatRangeHeader formats rng as an RFC 9110 HTTP Range header value ("bytes=...").
func FormatRangeHeader(rng ByteRange) (string, error) {
	if rng.Start < 0 {
		return fmt.Sprintf("bytes=-%d", -rng.Start), nil
	}
	if rng.End < 0 {
		return fmt.Sprintf("bytes=%d-", rng.Start), nil
	}
	if rng.End < rng.Start {
		return "", ErrInvalidRange
	}
	return fmt.Sprintf("bytes=%d-%d", rng.Start, rng.End), nil
}

// ParseHTTPRange parses a single-range RFC 9110 Range header ("bytes=start-end",
// "bytes=start-", or "bytes=-suffix"). Returns ok=false for empty, non-bytes, or
// multi-range headers (callers should fall back to serving the full object or 416).
func ParseHTTPRange(header string) (ByteRange, bool) {
	h := strings.TrimSpace(header)
	if !strings.HasPrefix(strings.ToLower(h), "bytes=") {
		return ByteRange{}, false
	}
	spec := strings.TrimSpace(h[len("bytes="):])
	if spec == "" || strings.Contains(spec, ",") {
		return ByteRange{}, false
	}
	startStr, endStr, ok := strings.Cut(spec, "-")
	if !ok {
		return ByteRange{}, false
	}
	startStr = strings.TrimSpace(startStr)
	endStr = strings.TrimSpace(endStr)
	if startStr == "" {
		// Suffix range: bytes=-N
		if endStr == "" {
			return ByteRange{}, false
		}
		n, err := strconv.ParseInt(endStr, 10, 64)
		if err != nil || n <= 0 {
			return ByteRange{}, false
		}
		return ByteRange{Start: -n, End: -1}, true
	}
	start, err := strconv.ParseInt(startStr, 10, 64)
	if err != nil || start < 0 {
		return ByteRange{}, false
	}
	if endStr == "" {
		return ByteRange{Start: start, End: -1}, true
	}
	end, err := strconv.ParseInt(endStr, 10, 64)
	if err != nil || end < start {
		return ByteRange{}, false
	}
	return ByteRange{Start: start, End: end}, true
}
