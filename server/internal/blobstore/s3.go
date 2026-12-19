package blobstore

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	// DefaultS3PartSizeBytes is the default chunk threshold (8 MiB) above which S3Store.Put
	// switches from single-shot PutObject to streaming Multipart Upload.
	DefaultS3PartSizeBytes int64 = 8 * 1024 * 1024
	// MinS3PartSizeBytes is the S3 / Cloudflare R2 minimum multipart part size (5 MiB).
	MinS3PartSizeBytes int64 = 5 * 1024 * 1024

	s3MaxRetries    = 3
	s3AbortTimeout  = 15 * time.Second
	s3MaxErrorBytes = 16 * 1024
	s3ListMaxKeys   = 1000
	s3MaxMultiparts = 10000
)

// S3Store implements Store against any S3-compatible object storage service
// (Cloudflare R2, AWS S3, MinIO, etc.) using AWS Signature Version 4.
type S3Store struct {
	endpoint       *url.URL
	sanitizedEP    string
	region         string
	bucket         string
	prefix         string // normalized "" or "prefix/"
	creds          s3Credentials
	forcePathStyle bool
	partSize       int64
	provider       string // "r2" | "s3" | "s3-compatible"
	client         *http.Client
	nowFn          func() time.Time
}

var _ Store = (*S3Store)(nil)

// NewS3Store validates cfg and constructs an S3-compatible Store.
func NewS3Store(cfg S3Config) (*S3Store, error) {
	bucket := strings.TrimSpace(cfg.Bucket)
	if bucket == "" {
		return nil, errors.New("s3 storage: bucket is required")
	}
	if strings.ContainsAny(bucket, "/\\ \t\r\n") {
		return nil, fmt.Errorf("s3 storage: invalid bucket name %q", bucket)
	}
	accessKey := strings.TrimSpace(cfg.AccessKeyID)
	secretKey := strings.TrimSpace(cfg.SecretAccessKey)
	if accessKey == "" || secretKey == "" {
		return nil, errors.New("s3 storage: access key id and secret access key are required")
	}

	accountID := strings.TrimSpace(cfg.AccountID)
	rawEndpoint := strings.TrimSpace(cfg.Endpoint)
	region := strings.TrimSpace(cfg.Region)

	if rawEndpoint == "" {
		if accountID != "" {
			rawEndpoint = fmt.Sprintf("https://%s.r2.cloudflarestorage.com", accountID)
		} else {
			if region == "" {
				region = "us-east-1"
			}
			rawEndpoint = fmt.Sprintf("https://s3.%s.amazonaws.com", region)
		}
	}
	if !strings.Contains(rawEndpoint, "://") {
		rawEndpoint = "https://" + rawEndpoint
	}
	ep, err := url.Parse(rawEndpoint)
	if err != nil {
		return nil, fmt.Errorf("s3 storage: invalid endpoint: %w", err)
	}
	if (ep.Scheme != "http" && ep.Scheme != "https") || ep.Host == "" {
		return nil, fmt.Errorf("s3 storage: endpoint must be an http(s) URL with a host")
	}
	ep.User = nil
	ep.RawQuery = ""
	ep.Fragment = ""
	ep.Path = strings.TrimRight(ep.Path, "/")

	hostLower := strings.ToLower(ep.Hostname())
	provider := "s3-compatible"
	switch {
	case accountID != "" || strings.HasSuffix(hostLower, ".r2.cloudflarestorage.com"):
		provider = "r2"
	case strings.HasSuffix(hostLower, ".amazonaws.com") || strings.HasSuffix(hostLower, ".amazonaws.com.cn"):
		provider = "s3"
	}

	if region == "" {
		if provider == "r2" {
			region = "auto"
		} else {
			region = "us-east-1"
		}
	}

	prefix := ""
	if p := strings.Trim(strings.TrimSpace(cfg.KeyPrefix), "/"); p != "" {
		validated, err := ValidatePrefix(p)
		if err != nil {
			return nil, fmt.Errorf("s3 storage: invalid key prefix: %w", err)
		}
		prefix = strings.TrimRight(validated, "/") + "/"
	}

	partSize := cfg.PartSizeBytes
	if partSize <= 0 {
		partSize = DefaultS3PartSizeBytes
	}
	if partSize < MinS3PartSizeBytes {
		partSize = MinS3PartSizeBytes
	}

	client := cfg.HTTPClient
	if client == nil {
		client = defaultS3HTTPClient()
	}

	return &S3Store{
		endpoint:       ep,
		sanitizedEP:    ep.Scheme + "://" + ep.Host,
		region:         region,
		bucket:         bucket,
		prefix:         prefix,
		creds:          s3Credentials{AccessKeyID: accessKey, SecretAccessKey: secretKey, SessionToken: strings.TrimSpace(cfg.SessionToken)},
		forcePathStyle: cfg.ForcePathStyle,
		partSize:       partSize,
		provider:       provider,
		client:         client,
		nowFn:          time.Now,
	}, nil
}

func defaultS3HTTPClient() *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			Proxy: http.ProxyFromEnvironment,
			DialContext: (&net.Dialer{
				Timeout:   15 * time.Second,
				KeepAlive: 30 * time.Second,
			}).DialContext,
			ForceAttemptHTTP2:     true,
			MaxIdleConns:          64,
			MaxIdleConnsPerHost:   16,
			IdleConnTimeout:       90 * time.Second,
			TLSHandshakeTimeout:   15 * time.Second,
			ResponseHeaderTimeout: 60 * time.Second,
			ExpectContinueTimeout: 2 * time.Second,
		},
	}
}

func (s *S3Store) now() time.Time {
	if s.nowFn != nil {
		return s.nowFn()
	}
	return time.Now()
}

func (s *S3Store) fullKey(cleanKey string) string {
	if s.prefix == "" {
		return cleanKey
	}
	return s.prefix + cleanKey
}

func (s *S3Store) stripPrefix(remoteKey string) (string, bool) {
	if s.prefix == "" {
		return remoteKey, true
	}
	if !strings.HasPrefix(remoteKey, s.prefix) {
		return "", false
	}
	return strings.TrimPrefix(remoteKey, s.prefix), true
}

func (s *S3Store) buildURL(remoteKey string, query url.Values) *url.URL {
	u := *s.endpoint
	basePath := strings.TrimRight(u.Path, "/")
	if s.forcePathStyle {
		if remoteKey == "" {
			u.Path = basePath + "/" + s.bucket
		} else {
			u.Path = basePath + "/" + s.bucket + "/" + remoteKey
		}
	} else {
		u.Host = s.bucket + "." + u.Host
		if remoteKey == "" {
			u.Path = basePath + "/"
		} else {
			u.Path = basePath + "/" + remoteKey
		}
	}
	u.RawPath = awsURIEncode(u.Path, false)
	if len(query) > 0 {
		u.RawQuery = canonicalQueryString(query)
	}
	return &u
}

func (s *S3Store) doSigned(
	ctx context.Context,
	method string,
	targetURL *url.URL,
	headers http.Header,
	body []byte,
	retryable bool,
) (*http.Response, error) {
	payloadHash := sha256HexBytes(body)
	attempts := 1
	if retryable {
		attempts = s3MaxRetries
	}
	var lastErr error
	for attempt := 0; attempt < attempts; attempt++ {
		if attempt > 0 {
			backoff := time.Duration(150*(1<<(attempt-1))) * time.Millisecond
			t := time.NewTimer(backoff)
			select {
			case <-ctx.Done():
				t.Stop()
				return nil, ctx.Err()
			case <-t.C:
			}
		}

		var bodyReader io.Reader
		if len(body) > 0 {
			bodyReader = bytes.NewReader(body)
		} else if method == http.MethodPut || method == http.MethodPost {
			bodyReader = http.NoBody
		}
		req, err := http.NewRequestWithContext(ctx, method, targetURL.String(), bodyReader)
		if err != nil {
			return nil, err
		}
		req.URL.RawPath = targetURL.RawPath
		req.ContentLength = int64(len(body))
		for k, vals := range headers {
			for _, v := range vals {
				req.Header.Add(k, v)
			}
		}
		signRequestV4(req, s.creds, s.region, payloadHash, s.now())

		resp, err := s.client.Do(req)
		if err != nil {
			lastErr = err
			if !retryable || ctx.Err() != nil {
				return nil, err
			}
			continue
		}
		if retryable && shouldRetryStatus(resp.StatusCode) && attempt+1 < attempts {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, s3MaxErrorBytes))
			_ = resp.Body.Close()
			lastErr = fmt.Errorf("s3 transient HTTP %d", resp.StatusCode)
			continue
		}
		return resp, nil
	}
	return nil, lastErr
}

func shouldRetryStatus(code int) bool {
	return code == http.StatusTooManyRequests ||
		code == http.StatusInternalServerError ||
		code == http.StatusBadGateway ||
		code == http.StatusServiceUnavailable ||
		code == http.StatusGatewayTimeout
}

type s3ErrorXML struct {
	XMLName xml.Name `xml:"Error"`
	Code    string   `xml:"Code"`
	Message string   `xml:"Message"`
}

func parseS3Error(resp *http.Response, op string) error {
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, s3MaxErrorBytes))
	var parsed s3ErrorXML
	if len(raw) > 0 {
		_ = xml.Unmarshal(raw, &parsed)
	}
	if parsed.Code == "NoSuchBucket" {
		msg := strings.TrimSpace(parsed.Message)
		if msg != "" {
			return fmt.Errorf("s3 %s: NoSuchBucket (%d): %s", op, resp.StatusCode, msg)
		}
		return fmt.Errorf("s3 %s: NoSuchBucket (%d)", op, resp.StatusCode)
	}
	if resp.StatusCode == http.StatusNotFound || parsed.Code == "NoSuchKey" || parsed.Code == "NotFound" {
		return ErrNotFound
	}
	if resp.StatusCode == http.StatusRequestedRangeNotSatisfiable || parsed.Code == "InvalidRange" {
		return ErrInvalidRange
	}
	if parsed.Code != "" {
		msg := strings.TrimSpace(parsed.Message)
		if msg != "" {
			return fmt.Errorf("s3 %s: %s (%d): %s", op, parsed.Code, resp.StatusCode, msg)
		}
		return fmt.Errorf("s3 %s: %s (%d)", op, parsed.Code, resp.StatusCode)
	}
	return fmt.Errorf("s3 %s: unexpected HTTP %d", op, resp.StatusCode)
}

func applyPutHeaders(h http.Header, opts PutOptions) {
	if opts.ContentType != "" {
		h.Set("Content-Type", opts.ContentType)
	}
	if opts.CacheControl != "" {
		h.Set("Cache-Control", opts.CacheControl)
	}
	for k, v := range opts.Metadata {
		clean := strings.ToLower(strings.TrimSpace(k))
		if clean != "" {
			h.Set("X-Amz-Meta-"+clean, v)
		}
	}
}

// Put streams r into key. Payloads smaller than PartSizeBytes are written in a single PutObject;
// larger streams use S3 Multipart Upload with constant memory bounded by PartSizeBytes.
func (s *S3Store) Put(ctx context.Context, key string, r io.Reader, opts ...PutOption) (int64, error) {
	cleanKey, err := ValidateKey(key)
	if err != nil {
		return 0, err
	}
	putOpts := ResolvePutOptions(cleanKey, opts...)
	remoteKey := s.fullKey(cleanKey)

	// Buffer up to partSize+1 dynamically so small uploads allocate only their own size.
	var firstBuf bytes.Buffer
	n, err := io.Copy(&firstBuf, io.LimitReader(r, s.partSize+1))
	if err != nil {
		return 0, err
	}
	if n <= s.partSize {
		if err := s.putObjectSingle(ctx, remoteKey, firstBuf.Bytes(), putOpts); err != nil {
			return 0, err
		}
		return n, nil
	}

	// Stream exceeded single-part threshold: switch to Multipart Upload.
	firstBytes := firstBuf.Bytes()
	part1 := firstBytes[:s.partSize]
	carryByte := firstBytes[s.partSize]
	return s.putObjectMultipart(ctx, remoteKey, part1, carryByte, r, putOpts)
}

func (s *S3Store) putObjectSingle(ctx context.Context, remoteKey string, data []byte, opts PutOptions) error {
	h := make(http.Header)
	applyPutHeaders(h, opts)
	resp, err := s.doSigned(ctx, http.MethodPut, s.buildURL(remoteKey, nil), h, data, true)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return parseS3Error(resp, "put object")
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	return nil
}

type initiateMultipartResult struct {
	UploadID string `xml:"UploadId"`
}

type completedPart struct {
	PartNumber int    `xml:"PartNumber"`
	ETag       string `xml:"ETag"`
}

type completeMultipartRequest struct {
	XMLName xml.Name        `xml:"CompleteMultipartUpload"`
	Parts   []completedPart `xml:"Part"`
}

func (s *S3Store) putObjectMultipart(
	ctx context.Context,
	remoteKey string,
	part1 []byte,
	carryByte byte,
	rest io.Reader,
	opts PutOptions,
) (int64, error) {
	uploadID, err := s.createMultipartUpload(ctx, remoteKey, opts)
	if err != nil {
		return 0, err
	}
	abort := func() {
		abortCtx, cancel := context.WithTimeout(context.Background(), s3AbortTimeout)
		defer cancel()
		_ = s.abortMultipartUpload(abortCtx, remoteKey, uploadID)
	}

	var (
		parts []completedPart
		total int64
	)

	etag, err := s.uploadPart(ctx, remoteKey, uploadID, 1, part1)
	if err != nil {
		abort()
		return 0, err
	}
	parts = append(parts, completedPart{PartNumber: 1, ETag: etag})
	total += int64(len(part1))

	buf := make([]byte, s.partSize)
	hasCarry := true
	partNum := 2

	for {
		if partNum > s3MaxMultiparts {
			abort()
			return 0, fmt.Errorf("s3 multipart upload exceeded %d parts", s3MaxMultiparts)
		}
		offset := 0
		if hasCarry {
			buf[0] = carryByte
			offset = 1
			hasCarry = false
		}
		n, readErr := io.ReadFull(rest, buf[offset:])
		chunkLen := offset + n
		if readErr != nil && !errors.Is(readErr, io.EOF) && !errors.Is(readErr, io.ErrUnexpectedEOF) {
			abort()
			return 0, readErr
		}
		if chunkLen > 0 {
			partETag, upErr := s.uploadPart(ctx, remoteKey, uploadID, partNum, buf[:chunkLen])
			if upErr != nil {
				abort()
				return 0, upErr
			}
			parts = append(parts, completedPart{PartNumber: partNum, ETag: partETag})
			total += int64(chunkLen)
			partNum++
		}
		if errors.Is(readErr, io.EOF) || errors.Is(readErr, io.ErrUnexpectedEOF) {
			break
		}
	}

	if err := s.completeMultipartUpload(ctx, remoteKey, uploadID, parts); err != nil {
		abort()
		return 0, err
	}
	return total, nil
}

func (s *S3Store) createMultipartUpload(ctx context.Context, remoteKey string, opts PutOptions) (string, error) {
	q := url.Values{"uploads": {""}}
	h := make(http.Header)
	applyPutHeaders(h, opts)
	resp, err := s.doSigned(ctx, http.MethodPost, s.buildURL(remoteKey, q), h, nil, true)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", parseS3Error(resp, "create multipart upload")
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	if err != nil {
		return "", err
	}
	var out initiateMultipartResult
	if err := xml.Unmarshal(raw, &out); err != nil || strings.TrimSpace(out.UploadID) == "" {
		return "", fmt.Errorf("s3 create multipart upload: missing UploadId in response")
	}
	return strings.TrimSpace(out.UploadID), nil
}

func (s *S3Store) uploadPart(ctx context.Context, remoteKey, uploadID string, partNumber int, data []byte) (string, error) {
	q := url.Values{
		"partNumber": {strconv.Itoa(partNumber)},
		"uploadId":   {uploadID},
	}
	resp, err := s.doSigned(ctx, http.MethodPut, s.buildURL(remoteKey, q), nil, data, true)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", parseS3Error(resp, fmt.Sprintf("upload part %d", partNumber))
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	etag := strings.TrimSpace(resp.Header.Get("ETag"))
	if etag == "" {
		return "", fmt.Errorf("s3 upload part %d: missing ETag in response", partNumber)
	}
	return etag, nil
}

func (s *S3Store) completeMultipartUpload(ctx context.Context, remoteKey, uploadID string, parts []completedPart) error {
	payload, err := xml.Marshal(completeMultipartRequest{Parts: parts})
	if err != nil {
		return err
	}
	q := url.Values{"uploadId": {uploadID}}
	h := http.Header{"Content-Type": {"application/xml"}}
	resp, err := s.doSigned(ctx, http.MethodPost, s.buildURL(remoteKey, q), h, payload, true)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return parseS3Error(resp, "complete multipart upload")
	}
	// S3 can report an inline <Error> XML payload even with HTTP 200 on CompleteMultipartUpload.
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	if err != nil {
		return err
	}
	var errBody s3ErrorXML
	if xml.Unmarshal(raw, &errBody) == nil && errBody.Code != "" {
		return fmt.Errorf("s3 complete multipart upload: %s: %s", errBody.Code, errBody.Message)
	}
	return nil
}

func (s *S3Store) abortMultipartUpload(ctx context.Context, remoteKey, uploadID string) error {
	q := url.Values{"uploadId": {uploadID}}
	resp, err := s.doSigned(ctx, http.MethodDelete, s.buildURL(remoteKey, q), nil, nil, false)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	return nil
}

// Get opens key for streaming download.
func (s *S3Store) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	cleanKey, err := ValidateKey(key)
	if err != nil {
		return nil, err
	}
	resp, err := s.doSigned(ctx, http.MethodGet, s.buildURL(s.fullKey(cleanKey), nil), nil, nil, true)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		defer resp.Body.Close()
		return nil, parseS3Error(resp, "get object")
	}
	return resp.Body, nil
}

// GetRange fetches a byte range of key via HTTP Range header.
// Only a 206 Partial Content response with a valid Content-Range matching rng is returned as
// partial (non-empty ContentRange). If upstream ignores Range and responds 200 OK, GetRange
// returns the full object stream with ContentRange == "" so callers serve 200 OK rather than
// splicing full bytes into a 206 Partial Content response.
func (s *S3Store) GetRange(ctx context.Context, key string, rng ByteRange) (*RangeObject, error) {
	cleanKey, err := ValidateKey(key)
	if err != nil {
		return nil, err
	}
	rangeHeader, err := FormatRangeHeader(rng)
	if err != nil {
		return nil, err
	}
	h := http.Header{"Range": {rangeHeader}}
	resp, err := s.doSigned(ctx, http.MethodGet, s.buildURL(s.fullKey(cleanKey), nil), h, nil, true)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusOK {
		meta := metaFromHeaders(cleanKey, resp.Header, resp.ContentLength)
		return &RangeObject{
			Body:         resp.Body,
			Meta:         meta,
			ContentRange: "",
			Length:       meta.Size,
		}, nil
	}
	if resp.StatusCode != http.StatusPartialContent {
		defer resp.Body.Close()
		return nil, parseS3Error(resp, "get object range")
	}
	contentRange := strings.TrimSpace(resp.Header.Get("Content-Range"))
	start, end, total, ok := ParseContentRange(contentRange)
	if !ok {
		_ = resp.Body.Close()
		return nil, fmt.Errorf("s3 get object range: invalid Content-Range %q on 206 response", contentRange)
	}
	wantStart, wantEnd, resolveErr := ResolveRange(rng, total)
	if resolveErr != nil || start != wantStart || end != wantEnd {
		_ = resp.Body.Close()
		return nil, fmt.Errorf("s3 get object range: Content-Range %q does not match requested range %q", contentRange, rangeHeader)
	}
	expectedLen := end - start + 1
	if resp.ContentLength >= 0 && resp.ContentLength != expectedLen {
		_ = resp.Body.Close()
		return nil, fmt.Errorf("s3 get object range: Content-Length %d does not match Content-Range %q", resp.ContentLength, contentRange)
	}
	meta := metaFromHeaders(cleanKey, resp.Header, resp.ContentLength)
	meta.Size = total
	return &RangeObject{
		Body:         resp.Body,
		Meta:         meta,
		ContentRange: fmt.Sprintf("bytes %d-%d/%d", start, end, total),
		Length:       expectedLen,
	}, nil
}

// ParseContentRange parses a satisfied RFC 9110 §14.4 byte Content-Range header
// ("bytes <start>-<end>/<total>") where 0 <= start <= end < total.
func ParseContentRange(header string) (start, end, total int64, ok bool) {
	cr := strings.TrimSpace(header)
	if len(cr) < len("bytes ") || !strings.EqualFold(cr[:len("bytes ")], "bytes ") {
		return 0, 0, 0, false
	}
	spec := strings.TrimSpace(cr[len("bytes "):])
	span, totalStr, hasSlash := strings.Cut(spec, "/")
	if !hasSlash || span == "" || totalStr == "" || totalStr == "*" {
		return 0, 0, 0, false
	}
	startStr, endStr, hasDash := strings.Cut(span, "-")
	if !hasDash || startStr == "" || endStr == "" {
		return 0, 0, 0, false
	}
	start, ok1 := parseNonNegDecimal(startStr)
	end, ok2 := parseNonNegDecimal(endStr)
	total, ok3 := parseNonNegDecimal(totalStr)
	if !ok1 || !ok2 || !ok3 || total <= 0 || end < start || end >= total {
		return 0, 0, 0, false
	}
	return start, end, total, true
}

func parseNonNegDecimal(s string) (int64, bool) {
	if s == "" {
		return 0, false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < 0 {
		return 0, false
	}
	return n, true
}

// Head retrieves object metadata without transferring the body.
func (s *S3Store) Head(ctx context.Context, key string) (ObjectMeta, error) {
	cleanKey, err := ValidateKey(key)
	if err != nil {
		return ObjectMeta{}, err
	}
	resp, err := s.doSigned(ctx, http.MethodHead, s.buildURL(s.fullKey(cleanKey), nil), nil, nil, true)
	if err != nil {
		return ObjectMeta{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return ObjectMeta{}, parseS3Error(resp, "head object")
	}
	return metaFromHeaders(cleanKey, resp.Header, resp.ContentLength), nil
}

func metaFromHeaders(cleanKey string, h http.Header, contentLength int64) ObjectMeta {
	size := contentLength
	if size < 0 {
		if cl := strings.TrimSpace(h.Get("Content-Length")); cl != "" {
			if n, err := strconv.ParseInt(cl, 10, 64); err == nil {
				size = n
			}
		}
	}
	var lastMod time.Time
	if lm := strings.TrimSpace(h.Get("Last-Modified")); lm != "" {
		if t, err := http.ParseTime(lm); err == nil {
			lastMod = t.UTC()
		}
	}
	var md map[string]string
	for k, vals := range h {
		lk := strings.ToLower(k)
		if strings.HasPrefix(lk, "x-amz-meta-") && len(vals) > 0 {
			if md == nil {
				md = make(map[string]string)
			}
			md[strings.TrimPrefix(lk, "x-amz-meta-")] = vals[0]
		}
	}
	return ObjectMeta{
		Key:          cleanKey,
		Size:         size,
		ContentType:  strings.TrimSpace(h.Get("Content-Type")),
		CacheControl: strings.TrimSpace(h.Get("Cache-Control")),
		ETag:         strings.TrimSpace(h.Get("ETag")),
		LastModified: lastMod,
		Metadata:     md,
	}
}

// Exists checks whether key is stored using a single HeadObject call.
func (s *S3Store) Exists(ctx context.Context, key string) (bool, error) {
	_, err := s.Head(ctx, key)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// Delete removes key from the bucket. Deleting an absent key succeeds (returns nil);
// missing buckets (NoSuchBucket) still return an error.
func (s *S3Store) Delete(ctx context.Context, key string) error {
	cleanKey, err := ValidateKey(key)
	if err != nil {
		return err
	}
	resp, err := s.doSigned(ctx, http.MethodDelete, s.buildURL(s.fullKey(cleanKey), nil), nil, nil, true)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		err := parseS3Error(resp, "delete object")
		if errors.Is(err, ErrNotFound) {
			return nil
		}
		return err
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	return nil
}

type listBucketV2Result struct {
	IsTruncated           bool   `xml:"IsTruncated"`
	NextContinuationToken string `xml:"NextContinuationToken"`
	Contents              []struct {
		Key string `xml:"Key"`
	} `xml:"Contents"`
}

// List returns all logical keys matching prefix via paginated ListObjectsV2.
func (s *S3Store) List(ctx context.Context, prefix string) ([]string, error) {
	cleanPrefix, err := ValidatePrefix(prefix)
	if err != nil {
		return nil, err
	}
	remotePrefix := s.prefix + cleanPrefix

	var (
		out   []string
		token string
	)
	for {
		q := url.Values{
			"list-type": {"2"},
			"max-keys":  {strconv.Itoa(s3ListMaxKeys)},
		}
		if remotePrefix != "" {
			q.Set("prefix", remotePrefix)
		}
		if token != "" {
			q.Set("continuation-token", token)
		}
		resp, err := s.doSigned(ctx, http.MethodGet, s.buildURL("", q), nil, nil, true)
		if err != nil {
			return nil, err
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			err := parseS3Error(resp, "list objects")
			_ = resp.Body.Close()
			return nil, err
		}
		raw, readErr := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if readErr != nil {
			return nil, readErr
		}
		var page listBucketV2Result
		if err := xml.Unmarshal(raw, &page); err != nil {
			return nil, fmt.Errorf("s3 list objects: decode xml: %w", err)
		}
		for _, item := range page.Contents {
			if logical, ok := s.stripPrefix(item.Key); ok && logical != "" {
				out = append(out, logical)
			}
		}
		if !page.IsTruncated || page.NextContinuationToken == "" {
			break
		}
		token = page.NextContinuationToken
	}
	sort.Strings(out)
	return out, nil
}

// PresignGet generates a short-lived SigV4 query-authenticated GET URL for key.
func (s *S3Store) PresignGet(_ context.Context, key string, opts PresignOptions) (string, error) {
	cleanKey, err := ValidateKey(key)
	if err != nil {
		return "", err
	}
	extra := url.Values{}
	if ct := strings.TrimSpace(opts.ContentType); ct != "" {
		extra.Set("response-content-type", ct)
	}
	if cd := strings.TrimSpace(opts.ContentDisposition); cd != "" {
		extra.Set("response-content-disposition", cd)
	}
	if cc := strings.TrimSpace(opts.CacheControl); cc != "" {
		extra.Set("response-cache-control", cc)
	}
	u := s.buildURL(s.fullKey(cleanKey), nil)
	return presignGetV4(u, s.creds, s.region, opts.EffectiveTTL(), extra, s.now()), nil
}

// Health verifies bucket reachability and credential validity via HeadBucket.
func (s *S3Store) Health(ctx context.Context) HealthResult {
	start := time.Now()
	res := HealthResult{
		Info:      s.Info(),
		CheckedAt: time.Now().UTC(),
	}
	resp, err := s.doSigned(ctx, http.MethodHead, s.buildURL("", nil), nil, nil, false)
	res.LatencyMS = time.Since(start).Milliseconds()
	if err != nil {
		res.Error = "storage endpoint unreachable"
		return res
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		res.OK = true
		return res
	}
	switch resp.StatusCode {
	case http.StatusForbidden:
		res.Error = "storage credentials rejected (403)"
	case http.StatusNotFound:
		res.Error = "storage bucket not found (404)"
	default:
		res.Error = fmt.Sprintf("storage health check failed (HTTP %d)", resp.StatusCode)
	}
	return res
}

// Info returns safe provider metadata without credentials.
func (s *S3Store) Info() ProviderInfo {
	return ProviderInfo{
		Driver:      DriverS3,
		Provider:    s.provider,
		Bucket:      s.bucket,
		Prefix:      strings.TrimRight(s.prefix, "/"),
		Endpoint:    s.sanitizedEP,
		Region:      s.region,
		Presignable: true,
	}
}

// Kind returns "s3".
func (s *S3Store) Kind() string { return DriverS3 }
