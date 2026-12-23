package drive

import (
	"errors"
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"path"
	"strings"
	"unicode/utf8"

	"github.com/SnowingFox/ton618/server/internal/blobstore"
)

const (
	// MaxFileBytes is the per-file size cap for Captain Drive (100 MiB).
	MaxFileBytes int64 = 100 << 20

	// DefaultWorkspaceQuotaBytes is the generous self-hosted default workspace quota (10 GiB).
	DefaultWorkspaceQuotaBytes int64 = 10 << 30

	maxDrivePathBytes    = 512
	maxDriveSegmentBytes = 255
)

var (
	// ErrInvalidPath is returned for malformed, empty, or traversal Drive paths.
	ErrInvalidPath = errors.New("invalid drive path")
	// ErrTooLarge is returned when an upload exceeds MaxFileBytes (100 MiB).
	ErrTooLarge = errors.New("file exceeds the 100 MiB Drive limit")
	// ErrQuotaExceeded is returned when an upload would exceed the workspace's Drive quota.
	ErrQuotaExceeded = errors.New("workspace Drive storage quota exceeded")
	// ErrFolderInTheWay is returned for a sandbox file whose path is a folder in Drive.
	ErrFolderInTheWay = errors.New("path conflicts with remote folder")
	// ErrStorageUnavailable is returned when no storage provider or database is wired.
	ErrStorageUnavailable = errors.New("drive storage is not configured")
)

func isReservedSandboxSegment(seg string) bool {
	return strings.EqualFold(seg, syncManifestName) || strings.HasPrefix(strings.ToLower(seg), ".ton618-tmp-")
}

// NormalizePath validates and canonicalizes a slash-separated relative Drive path.
// Leading and trailing slashes are trimmed; consecutive slashes are collapsed.
// When allowEmpty is true, "" and "/" return "", nil (representing the Drive root).
func NormalizePath(raw string, allowEmpty bool) (string, error) {
	s := strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/")
	if !utf8.ValidString(s) {
		return "", fmt.Errorf("%w: path contains invalid UTF-8", ErrInvalidPath)
	}
	if strings.ContainsRune(s, '\x00') {
		return "", fmt.Errorf("%w: path contains NUL byte", ErrInvalidPath)
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return "", fmt.Errorf("%w: path contains control character", ErrInvalidPath)
		}
	}
	s = strings.Trim(s, "/")
	if s == "" {
		if allowEmpty {
			return "", nil
		}
		return "", fmt.Errorf("%w: path is required", ErrInvalidPath)
	}
	rawParts := strings.Split(s, "/")
	parts := make([]string, 0, len(rawParts))
	for _, seg := range rawParts {
		if seg == "" {
			continue
		}
		seg = strings.TrimSpace(seg)
		if seg == "" || seg == "." || seg == ".." {
			return "", fmt.Errorf("%w: invalid segment %q", ErrInvalidPath, seg)
		}
		if isReservedSandboxSegment(seg) {
			return "", fmt.Errorf("%w: reserved segment %q", ErrInvalidPath, seg)
		}
		if len(seg) > maxDriveSegmentBytes {
			return "", fmt.Errorf("%w: segment %q is too long", ErrInvalidPath, seg)
		}
		parts = append(parts, seg)
	}
	if len(parts) == 0 {
		if allowEmpty {
			return "", nil
		}
		return "", fmt.Errorf("%w: path is required", ErrInvalidPath)
	}
	clean := strings.Join(parts, "/")
	if len(clean) > maxDrivePathBytes {
		return "", fmt.Errorf("%w: path exceeds %d bytes", ErrInvalidPath, maxDrivePathBytes)
	}
	return clean, nil
}

// trimUTF8Bytes truncates s to at most maxBytes on a valid UTF-8 rune boundary.
func trimUTF8Bytes(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	n := maxBytes
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	out := s[:n]
	for len(out) > 0 && !utf8.ValidString(out) {
		out = out[:len(out)-1]
	}
	return out
}

// SanitizeFilename strips path separators and control characters from an uploaded filename and
// truncates to maxDriveSegmentBytes on a valid UTF-8 rune boundary.
func SanitizeFilename(raw string) string {
	s := strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/")
	if i := strings.LastIndexByte(s, '/'); i >= 0 {
		s = s[i+1:]
	}
	var b strings.Builder
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			continue
		}
		b.WriteRune(r)
	}
	clean := strings.TrimSpace(b.String())
	if len(clean) > maxDriveSegmentBytes {
		ext := path.Ext(clean)
		if ext != "" && len(ext) < len(clean) && len(ext) <= 32 {
			stem := strings.TrimSuffix(clean, ext)
			if trimmed := strings.TrimSpace(trimUTF8Bytes(stem, maxDriveSegmentBytes-len(ext))); trimmed != "" {
				clean = trimmed + ext
			} else {
				clean = strings.TrimSpace(trimUTF8Bytes(clean, maxDriveSegmentBytes))
			}
		} else {
			clean = strings.TrimSpace(trimUTF8Bytes(clean, maxDriveSegmentBytes))
		}
	}
	if clean == "" || clean == "." || clean == ".." || isReservedSandboxSegment(clean) {
		return "file"
	}
	return clean
}

// DriveBlobKey returns the content-addressed storage key for a workspace's Drive blob:
// "drive/<workspaceID>/sha256/<ab>/<rest>".
func DriveBlobKey(workspaceID, sha256Hex string) string {
	ws := strings.Trim(strings.TrimSpace(workspaceID), "/")
	if ws == "" {
		ws = "default"
	}
	return blobstore.ContentKey("drive/"+ws, sha256Hex)
}

// ContentURL returns the canonical API URL for a Drive file:
// /api/drive/<captainId>/files/<escaped-path>.
func ContentURL(captainID, cleanPath string) string {
	segs := strings.Split(strings.Trim(cleanPath, "/"), "/")
	escaped := make([]string, 0, len(segs))
	for _, seg := range segs {
		if seg != "" {
			escaped = append(escaped, url.PathEscape(seg))
		}
	}
	return "/api/drive/" + url.PathEscape(captainID) + "/files/" + strings.Join(escaped, "/")
}

// VersionContentURL returns the version-pinned API URL for a specific historical version of a Drive file.
func VersionContentURL(captainID, cleanPath string, version int) string {
	return VersionContentURLWithSHA(captainID, cleanPath, version, "")
}

// VersionContentURLWithSHA returns the version-pinned API URL for a specific historical version,
// including its verified sha256 token when available so clients and HTTP handlers can safely apply
// immutable caching only when the URL binds both version and content digest.
func VersionContentURLWithSHA(captainID, cleanPath string, version int, sha256Hex string) string {
	base := ContentURL(captainID, cleanPath)
	if version <= 0 {
		return base
	}
	sha := strings.ToLower(strings.TrimSpace(sha256Hex))
	if sha != "" {
		return fmt.Sprintf("%s?v=%d&sha=%s", base, version, url.QueryEscape(sha))
	}
	return fmt.Sprintf("%s?v=%d", base, version)
}

var extMIMEMap = map[string]string{
	".png":      "image/png",
	".jpg":      "image/jpeg",
	".jpeg":     "image/jpeg",
	".gif":      "image/gif",
	".webp":     "image/webp",
	".avif":     "image/avif",
	".bmp":      "image/bmp",
	".ico":      "image/x-icon",
	".svg":      "image/svg+xml",
	".pdf":      "application/pdf",
	".md":       "text/markdown",
	".markdown": "text/markdown",
	".mdx":      "text/markdown",
	".txt":      "text/plain",
	".log":      "text/plain",
	".json":     "application/json",
	".jsonl":    "application/x-ndjson",
	".csv":      "text/csv",
	".tsv":      "text/tab-separated-values",
	".yaml":     "application/yaml",
	".yml":      "application/yaml",
	".toml":     "application/toml",
	".xml":      "application/xml",
	".html":     "text/html",
	".htm":      "text/html",
	".css":      "text/css",
	".js":       "text/javascript",
	".mjs":      "text/javascript",
	".ts":       "text/typescript",
	".tsx":      "text/typescript",
	".jsx":      "text/javascript",
	".go":       "text/x-go",
	".py":       "text/x-python",
	".rs":       "text/x-rust",
	".sh":       "text/x-shellscript",
	".sql":      "application/sql",
	".zip":      "application/zip",
	".gz":       "application/gzip",
	".tar":      "application/x-tar",
	".mp4":      "video/mp4",
	".webm":     "video/webm",
	".mp3":      "audio/mpeg",
	".wav":      "audio/wav",
}

// DetectMIME resolves a canonical media type from extension, declared MIME, and content sniffing.
func DetectMIME(cleanPath, declared string, head []byte) string {
	norm := func(raw string) string {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			return ""
		}
		if mt, _, err := mime.ParseMediaType(raw); err == nil && mt != "" {
			raw = mt
		}
		raw = strings.ToLower(strings.TrimSpace(raw))
		if raw == "image/jpg" {
			return "image/jpeg"
		}
		return raw
	}

	ext := strings.ToLower(path.Ext(cleanPath))
	if byExt, ok := extMIMEMap[ext]; ok {
		// Trust known extensions for formats http.DetectContentType misclassifies as text/plain (md, svg, json, yaml, ts).
		if strings.HasPrefix(byExt, "text/") || byExt == "image/svg+xml" || byExt == "application/json" ||
			byExt == "application/yaml" || byExt == "application/toml" || byExt == "application/sql" {
			return byExt
		}
	}
	if d := norm(declared); d != "" && d != "application/octet-stream" {
		return d
	}
	if byExt, ok := extMIMEMap[ext]; ok {
		return byExt
	}
	if len(head) > 0 {
		if s := norm(http.DetectContentType(head)); s != "" {
			return s
		}
	}
	if ext != "" {
		if s := norm(mime.TypeByExtension(ext)); s != "" {
			return s
		}
	}
	return "application/octet-stream"
}

// SafeRasterImageMIMEs are image formats served inline without script risk.
var SafeRasterImageMIMEs = map[string]bool{
	"image/png":    true,
	"image/jpeg":   true,
	"image/gif":    true,
	"image/webp":   true,
	"image/avif":   true,
	"image/bmp":    true,
	"image/x-icon": true,
}

// IsPreviewableTextMIME reports whether mimeType can be previewed safely as plain text / code / markdown.
func IsPreviewableTextMIME(mimeType string) bool {
	m := strings.ToLower(strings.TrimSpace(mimeType))
	if m == "text/html" {
		// Never serve HTML inline as text/html; serve as text/plain when previewing source.
		return true
	}
	if strings.HasPrefix(m, "text/") {
		return true
	}
	switch m {
	case "application/json", "application/x-ndjson", "application/yaml", "application/toml",
		"application/xml", "application/sql", "application/javascript":
		return true
	}
	return false
}

// ExtractSandboxDriveRelPath returns the canonical Drive path if raw points inside
// `/workspace/.drive/...` or `.drive/...` (used as fallback when a cloud sandbox was reclaimed).
func ExtractSandboxDriveRelPath(raw string) (string, bool) {
	p := strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/")
	p = strings.TrimPrefix(p, "file://")
	p = strings.TrimPrefix(p, "./")
	var rel string
	switch {
	case strings.HasPrefix(p, "/workspace/.drive/"):
		rel = strings.TrimPrefix(p, "/workspace/.drive/")
	case strings.HasPrefix(p, ".drive/"):
		rel = strings.TrimPrefix(p, ".drive/")
	default:
		if idx := strings.Index(p, "/.drive/"); idx >= 0 {
			rel = p[idx+len("/.drive/"):]
		} else {
			return "", false
		}
	}
	clean, err := NormalizePath(rel, false)
	if err != nil {
		return "", false
	}
	return clean, true
}
