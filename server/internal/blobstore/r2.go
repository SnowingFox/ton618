package blobstore

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awshttp "github.com/aws/aws-sdk-go-v2/aws/transport/http"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"

	"github.com/SnowingFox/ton618/server/internal/config"
)

// R2 stores objects in a Cloudflare R2 bucket through its S3-compatible API.
//
// R2 specifics: region "auto"; request checksums only when an operation requires them (R2
// rejects the SDK's default CRC32 trailers); one write per second per key, so callers use
// unique keys; If-None-Match: * for create-only writes (PutIfAbsent).
type R2 struct {
	client   *s3.Client
	bucket   string
	endpoint string
}

var (
	_ Store             = (*R2)(nil)
	_ ConditionalPutter = (*R2)(nil)
	_ InfoLister        = (*R2)(nil)
)

// NewR2 returns the R2 driver for cfg. AccessKeyID, SecretAccessKey, Bucket and either
// AccountID or Endpoint are required. Endpoint overrides https://<account>.r2.cloudflarestorage.com
// (a local S3 server or MinIO in tests) and switches to path-style addressing.
func NewR2(_ context.Context, cfg config.R2Config) (*R2, error) {
	var missing []string
	if strings.TrimSpace(cfg.AccessKeyID) == "" {
		missing = append(missing, "TON618_R2_ACCESS_KEY_ID")
	}
	if strings.TrimSpace(cfg.SecretAccessKey) == "" {
		missing = append(missing, "TON618_R2_SECRET_ACCESS_KEY")
	}
	if strings.TrimSpace(cfg.Bucket) == "" {
		missing = append(missing, "TON618_R2_BUCKET")
	}
	if strings.TrimSpace(cfg.AccountID) == "" && strings.TrimSpace(cfg.Endpoint) == "" {
		missing = append(missing, "TON618_R2_ACCOUNT_ID (or TON618_R2_ENDPOINT)")
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("r2 blob store: missing %s", strings.Join(missing, ", "))
	}
	endpoint := strings.TrimRight(strings.TrimSpace(cfg.Endpoint), "/")
	pathStyle := endpoint != ""
	if endpoint == "" {
		endpoint = "https://" + strings.TrimSpace(cfg.AccountID) + ".r2.cloudflarestorage.com"
	}
	// No config.LoadDefaultConfig: the server must never pick up AWS_* variables or
	// ~/.aws files of whoever runs it. Everything comes from TON618_R2_*.
	client := s3.New(s3.Options{
		Region:       "auto",
		BaseEndpoint: aws.String(endpoint),
		UsePathStyle: pathStyle,
		Credentials: aws.NewCredentialsCache(credentials.NewStaticCredentialsProvider(
			strings.TrimSpace(cfg.AccessKeyID), strings.TrimSpace(cfg.SecretAccessKey), "")),
		RequestChecksumCalculation: aws.RequestChecksumCalculationWhenRequired,
		ResponseChecksumValidation: aws.ResponseChecksumValidationWhenRequired,
		HTTPClient:                 awshttp.NewBuildableClient().WithTimeout(10 * time.Minute),
		RetryMaxAttempts:           4,
	})
	return &R2{client: client, bucket: strings.TrimSpace(cfg.Bucket), endpoint: endpoint}, nil
}

func (r *R2) Kind() string { return "r2" }

func (r *R2) String() string { return "r2 bucket " + r.bucket + " at " + r.endpoint }

// Bucket is the bucket objects are stored in.
func (r *R2) Bucket() string { return r.bucket }

func (r *R2) Put(ctx context.Context, key string, body io.Reader) (int64, error) {
	return r.put(ctx, key, body, false)
}

// PutIfAbsent creates the object only when key is free (If-None-Match: *). An existing key
// returns ErrExists (412 Precondition Failed).
func (r *R2) PutIfAbsent(ctx context.Context, key string, body io.Reader) (int64, error) {
	return r.put(ctx, key, body, true)
}

func (r *R2) put(ctx context.Context, key string, body io.Reader, ifAbsent bool) (int64, error) {
	if err := validKey(key); err != nil {
		return 0, err
	}
	rs, size, cleanup, err := seekable(body)
	if err != nil {
		return 0, err
	}
	defer cleanup()
	in := &s3.PutObjectInput{
		Bucket:        aws.String(r.bucket),
		Key:           aws.String(key),
		Body:          rs,
		ContentLength: aws.Int64(size),
	}
	if ifAbsent {
		in.IfNoneMatch = aws.String("*")
	}
	if _, err := r.client.PutObject(ctx, in); err != nil {
		if ifAbsent && (httpStatus(err) == http.StatusPreconditionFailed || httpStatus(err) == http.StatusConflict) {
			return 0, ErrExists
		}
		return 0, fmt.Errorf("r2 put %s: %w", key, err)
	}
	return size, nil
}

func (r *R2) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	if err := validKey(key); err != nil {
		return nil, err
	}
	out, err := r.client.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(r.bucket), Key: aws.String(key)})
	if err != nil {
		if notFound(err) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("r2 get %s: %w", key, err)
	}
	return out.Body, nil
}

func (r *R2) Exists(ctx context.Context, key string) (bool, error) {
	if err := validKey(key); err != nil {
		return false, err
	}
	_, err := r.client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: aws.String(r.bucket), Key: aws.String(key)})
	if err != nil {
		if notFound(err) {
			return false, nil
		}
		return false, fmt.Errorf("r2 head %s: %w", key, err)
	}
	return true, nil
}

// Delete removes key (deleting a missing key is not an error).
func (r *R2) Delete(ctx context.Context, key string) error {
	if err := validKey(key); err != nil {
		return err
	}
	_, err := r.client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: aws.String(r.bucket), Key: aws.String(key)})
	if err != nil && !notFound(err) {
		return fmt.Errorf("r2 delete %s: %w", key, err)
	}
	return nil
}

func (r *R2) List(ctx context.Context, prefix string) ([]string, error) {
	infos, err := r.ListInfo(ctx, prefix)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(infos))
	for _, o := range infos {
		out = append(out, o.Key)
	}
	return out, nil
}

// ListInfo lists every object under prefix (all ListObjectsV2 pages).
func (r *R2) ListInfo(ctx context.Context, prefix string) ([]ObjectInfo, error) {
	out := []ObjectInfo{}
	p := s3.NewListObjectsV2Paginator(r.client, &s3.ListObjectsV2Input{
		Bucket: aws.String(r.bucket),
		Prefix: aws.String(prefix),
	})
	for p.HasMorePages() {
		page, err := p.NextPage(ctx)
		if err != nil {
			return nil, fmt.Errorf("r2 list %s: %w", prefix, err)
		}
		for _, o := range page.Contents {
			info := ObjectInfo{Key: aws.ToString(o.Key), Size: aws.ToInt64(o.Size)}
			if o.LastModified != nil {
				info.ModTime = o.LastModified.UTC()
			}
			out = append(out, info)
		}
	}
	return out, nil
}

func validKey(key string) error {
	if key == "" || strings.HasPrefix(key, "/") || strings.Contains(key, "..") {
		return fmt.Errorf("invalid blob key %q", key)
	}
	return nil
}

// seekable returns body as a ReadSeeker with its remaining size. S3 needs the length up front
// and the SDK cannot sign an unseekable body, so anything else is spooled to a temp file.
func seekable(body io.Reader) (io.ReadSeeker, int64, func(), error) {
	if rs, ok := body.(io.ReadSeeker); ok {
		cur, err := rs.Seek(0, io.SeekCurrent)
		if err == nil {
			end, err := rs.Seek(0, io.SeekEnd)
			if err == nil {
				if _, err := rs.Seek(cur, io.SeekStart); err == nil {
					return rs, end - cur, func() {}, nil
				}
			}
		}
	}
	tmp, err := os.CreateTemp("", "ton618-r2-put-*")
	if err != nil {
		return nil, 0, nil, err
	}
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
	}
	n, err := io.Copy(tmp, body)
	if err == nil {
		_, err = tmp.Seek(0, io.SeekStart)
	}
	if err != nil {
		cleanup()
		return nil, 0, nil, err
	}
	return tmp, n, cleanup, nil
}

func httpStatus(err error) int {
	var re *awshttp.ResponseError
	if errors.As(err, &re) {
		return re.HTTPStatusCode()
	}
	return 0
}

func notFound(err error) bool {
	var nsk *s3types.NoSuchKey
	var nf *s3types.NotFound
	if errors.As(err, &nsk) || errors.As(err, &nf) {
		return true
	}
	var ae smithy.APIError
	if errors.As(err, &ae) && (ae.ErrorCode() == "NoSuchKey" || ae.ErrorCode() == "NotFound") {
		return true
	}
	return httpStatus(err) == http.StatusNotFound
}
