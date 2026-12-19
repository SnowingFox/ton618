package blobstore

import (
	"fmt"
	"net/http"
	"strings"
)

// OpenConfig selects and configures a storage provider for Open().
type OpenConfig struct {
	Driver   string // "local" (default) | "s3" (also accepts "r2")
	LocalDir string
	S3       S3Config
}

// S3Config configures the S3-compatible storage driver (Cloudflare R2, AWS S3, MinIO, etc.).
type S3Config struct {
	Endpoint        string // e.g. https://<account>.r2.cloudflarestorage.com or https://s3.us-east-1.amazonaws.com
	Region          string // e.g. "auto" (R2) or "us-east-1" (AWS S3)
	Bucket          string
	KeyPrefix       string // optional logical prefix prepended to every object key
	AccessKeyID     string
	SecretAccessKey string
	SessionToken    string // optional STS / R2 temporary-credentials session token
	ForcePathStyle  bool   // true for R2 / MinIO / custom endpoints; false for AWS virtual-host style
	AccountID       string // optional Cloudflare R2 account ID (derives Endpoint when empty)
	PartSizeBytes   int64  // multipart upload chunk size (default 8 MiB, min 5 MiB per S3 spec)
	HTTPClient      *http.Client
}

// NormalizeDriver maps driver aliases ("", "local", "fs", "file" -> "local";
// "s3", "r2", "aws", "cloudflare-r2" -> "s3"). Unknown values are returned lowercased
// so Open() can reject typos with a clear error.
func NormalizeDriver(raw string) string {
	v := strings.ToLower(strings.TrimSpace(raw))
	switch v {
	case "", "local", "fs", "file":
		return DriverLocal
	case "s3", "r2", "aws", "cloudflare-r2":
		return DriverS3
	default:
		return v
	}
}

// Open constructs the configured Store driver.
func Open(cfg OpenConfig) (Store, error) {
	switch drv := NormalizeDriver(cfg.Driver); drv {
	case DriverLocal:
		return NewLocalFS(cfg.LocalDir)
	case DriverS3:
		return NewS3Store(cfg.S3)
	default:
		return nil, fmt.Errorf("unsupported storage driver %q (expected %q or %q)", drv, DriverLocal, DriverS3)
	}
}
