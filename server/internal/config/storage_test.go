package config

import (
	"testing"
	"time"
)

func TestLoadStorageConfigDefaultsAndFallbacks(t *testing.T) {
	fromMap := func(m map[string]string) func(string) string {
		return func(k string) string { return m[k] }
	}

	// 1. Default is local.
	def := LoadStorageConfig(fromMap(nil))
	if def.Driver != "local" {
		t.Fatalf("default driver = %q, want local", def.Driver)
	}
	if def.PresignTTL != 5*time.Minute || def.PresignRedirect {
		t.Fatalf("unexpected presign defaults: ttl=%v redirect=%v", def.PresignTTL, def.PresignRedirect)
	}
	if def.S3.PartSizeBytes != 8*1024*1024 {
		t.Fatalf("default part size = %d, want 8 MiB", def.S3.PartSizeBytes)
	}

	// 2. TON618_BLOB_DRIVER fallback + TON618_R2_* fallback.
	r2 := LoadStorageConfig(fromMap(map[string]string{
		"TON618_BLOB_DRIVER":          "r2",
		"TON618_R2_ACCOUNT_ID":        "acct-999",
		"TON618_R2_BUCKET":            "my-r2",
		"TON618_R2_ACCESS_KEY_ID":     "ak-r2",
		"TON618_R2_SECRET_ACCESS_KEY": "sk-r2",
		"TON618_R2_PREFIX":            "prod",
	}))
	if r2.Driver != "r2" || r2.S3.Bucket != "my-r2" || r2.S3.AccountID != "acct-999" ||
		r2.S3.KeyPrefix != "prod" || !r2.S3.ForcePathStyle {
		t.Fatalf("unexpected R2 fallback config: %+v", r2)
	}

	// 3. TON618_STORAGE_DRIVER overrides TON618_BLOB_DRIVER, AWS S3 defaults virtual-host.
	s3 := LoadStorageConfig(fromMap(map[string]string{
		"TON618_BLOB_DRIVER":                "local",
		"TON618_STORAGE_DRIVER":             "s3",
		"TON618_STORAGE_S3_REGION":          "us-west-2",
		"TON618_STORAGE_S3_BUCKET":          "my-aws-bucket",
		"TON618_STORAGE_S3_ACCESS_KEY_ID":   "ak-s3",
		"TON618_STORAGE_S3_SECRET_ACCESS_KEY": "sk-s3",
		"TON618_STORAGE_S3_SESSION_TOKEN":   "tok-s3",
		"TON618_STORAGE_S3_PART_SIZE_MB":    "16",
		"TON618_STORAGE_PRESIGN_TTL":        "2m",
		"TON618_STORAGE_PRESIGN_REDIRECT":   "true",
	}))
	if s3.Driver != "s3" || s3.S3.Region != "us-west-2" || s3.S3.Bucket != "my-aws-bucket" ||
		s3.S3.SessionToken != "tok-s3" || s3.S3.ForcePathStyle || s3.S3.PartSizeBytes != 16*1024*1024 ||
		s3.PresignTTL != 2*time.Minute || !s3.PresignRedirect {
		t.Fatalf("unexpected S3 config: %+v", s3)
	}

	// 4. Part size below 5 MiB clamped to 5 MiB, TTL above 1h clamped to 1h.
	clamped := LoadStorageConfig(fromMap(map[string]string{
		"TON618_STORAGE_S3_PART_SIZE_MB": "1",
		"TON618_STORAGE_PRESIGN_TTL":     "24h",
	}))
	if clamped.S3.PartSizeBytes != 5*1024*1024 || clamped.PresignTTL != time.Hour {
		t.Fatalf("clamping failed: part=%d ttl=%v", clamped.S3.PartSizeBytes, clamped.PresignTTL)
	}

	// 5. Ambient AWS_* env vars are never read as server storage credentials (so spawned local turns
	// cannot inherit server storage keys and personal AWS CLI creds are untouched).
	ambient := LoadStorageConfig(fromMap(map[string]string{
		"TON618_STORAGE_DRIVER": "s3",
		"AWS_REGION":            "eu-west-1",
		"AWS_ACCESS_KEY_ID":     "ambient-ak",
		"AWS_SECRET_ACCESS_KEY": "ambient-sk",
		"AWS_SESSION_TOKEN":     "ambient-tok",
	}))
	if ambient.S3.AccessKeyID != "" || ambient.S3.SecretAccessKey != "" || ambient.S3.SessionToken != "" || ambient.S3.Region != "" {
		t.Fatalf("ambient AWS_* env vars must not populate S3StorageConfig: %+v", ambient.S3)
	}
}
