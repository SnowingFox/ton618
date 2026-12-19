package blobstore

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	emptyPayloadSHA256 = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	unsignedPayload    = "UNSIGNED-PAYLOAD"
	sigV4Algorithm     = "AWS4-HMAC-SHA256"
	sigV4ServiceS3     = "s3"
)

type s3Credentials struct {
	AccessKeyID     string
	SecretAccessKey string
	SessionToken    string
}

// awsURIEncode encodes s per AWS SigV4 (RFC 3986 unreserved characters only; space is %20).
// When encodeSlash is false, '/' is left unencoded (canonical URI paths).
func awsURIEncode(s string, encodeSlash bool) string {
	const hexChars = "0123456789ABCDEF"
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'A' && c <= 'Z') ||
			(c >= 'a' && c <= 'z') ||
			(c >= '0' && c <= '9') ||
			c == '-' || c == '_' || c == '.' || c == '~' ||
			(!encodeSlash && c == '/') {
			b.WriteByte(c)
		} else {
			b.WriteByte('%')
			b.WriteByte(hexChars[c>>4])
			b.WriteByte(hexChars[c&0x0f])
		}
	}
	return b.String()
}

type queryPair struct {
	key string
	val string
}

// canonicalQueryString encodes and sorts query parameters per AWS SigV4.
func canonicalQueryString(q url.Values) string {
	if len(q) == 0 {
		return ""
	}
	pairs := make([]queryPair, 0, len(q))
	for k, vals := range q {
		ek := awsURIEncode(k, true)
		if len(vals) == 0 {
			pairs = append(pairs, queryPair{key: ek, val: ""})
			continue
		}
		for _, v := range vals {
			pairs = append(pairs, queryPair{key: ek, val: awsURIEncode(v, true)})
		}
	}
	sort.Slice(pairs, func(i, j int) bool {
		if pairs[i].key != pairs[j].key {
			return pairs[i].key < pairs[j].key
		}
		return pairs[i].val < pairs[j].val
	})
	var b strings.Builder
	for i, p := range pairs {
		if i > 0 {
			b.WriteByte('&')
		}
		b.WriteString(p.key)
		b.WriteByte('=')
		b.WriteString(p.val)
	}
	return b.String()
}

func sha256HexBytes(b []byte) string {
	if len(b) == 0 {
		return emptyPayloadSHA256
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func hmacSHA256(key []byte, data string) []byte {
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte(data))
	return mac.Sum(nil)
}

func deriveSigningKey(secretKey, dateStamp, region, service string) []byte {
	kDate := hmacSHA256([]byte("AWS4"+secretKey), dateStamp)
	kRegion := hmacSHA256(kDate, region)
	kService := hmacSHA256(kRegion, service)
	return hmacSHA256(kService, "aws4_request")
}

func canonicalHost(scheme, host string) string {
	h := strings.TrimSpace(host)
	switch strings.ToLower(scheme) {
	case "http":
		h = strings.TrimSuffix(h, ":80")
	case "https":
		h = strings.TrimSuffix(h, ":443")
	}
	return h
}

func collapseSpaces(s string) string {
	return strings.Join(strings.Fields(strings.TrimSpace(s)), " ")
}

func shouldSignHeader(lowerName string) bool {
	if lowerName == "host" ||
		lowerName == "content-type" ||
		lowerName == "cache-control" ||
		lowerName == "range" ||
		strings.HasPrefix(lowerName, "x-amz-") {
		return true
	}
	return false
}

// signRequestV4 signs req in place with AWS Signature Version 4 header authorization.
// payloadHash must be the lowercase hex sha256 of the request body (or emptyPayloadSHA256).
func signRequestV4(req *http.Request, creds s3Credentials, region, payloadHash string, now time.Time) {
	if payloadHash == "" {
		payloadHash = emptyPayloadSHA256
	}
	utc := now.UTC()
	amzDate := utc.Format("20060102T150405Z")
	dateStamp := utc.Format("20060102")

	host := req.Host
	if host == "" {
		host = req.URL.Host
	}
	host = canonicalHost(req.URL.Scheme, host)
	req.Host = host

	req.Header.Set("X-Amz-Date", amzDate)
	req.Header.Set("X-Amz-Content-Sha256", payloadHash)
	if creds.SessionToken != "" {
		req.Header.Set("X-Amz-Security-Token", creds.SessionToken)
	} else {
		req.Header.Del("X-Amz-Security-Token")
	}
	req.Header.Del("Authorization")

	headers := map[string]string{
		"host": host,
	}
	for k, vals := range req.Header {
		lk := strings.ToLower(k)
		if !shouldSignHeader(lk) || len(vals) == 0 {
			continue
		}
		cleaned := make([]string, len(vals))
		for i, v := range vals {
			cleaned[i] = collapseSpaces(v)
		}
		headers[lk] = strings.Join(cleaned, ",")
	}

	names := make([]string, 0, len(headers))
	for k := range headers {
		names = append(names, k)
	}
	sort.Strings(names)

	var canonHeaders strings.Builder
	for _, k := range names {
		canonHeaders.WriteString(k)
		canonHeaders.WriteByte(':')
		canonHeaders.WriteString(headers[k])
		canonHeaders.WriteByte('\n')
	}
	signedHeaders := strings.Join(names, ";")

	uriPath := req.URL.Path
	if uriPath == "" {
		uriPath = "/"
	}
	canonURI := awsURIEncode(uriPath, false)
	canonQuery := canonicalQueryString(req.URL.Query())

	canonicalReq := strings.Join([]string{
		req.Method,
		canonURI,
		canonQuery,
		canonHeaders.String(),
		signedHeaders,
		payloadHash,
	}, "\n")

	scope := fmt.Sprintf("%s/%s/%s/aws4_request", dateStamp, region, sigV4ServiceS3)
	stringToSign := strings.Join([]string{
		sigV4Algorithm,
		amzDate,
		scope,
		sha256HexBytes([]byte(canonicalReq)),
	}, "\n")

	signingKey := deriveSigningKey(creds.SecretAccessKey, dateStamp, region, sigV4ServiceS3)
	signature := hex.EncodeToString(hmacSHA256(signingKey, stringToSign))

	authHeader := fmt.Sprintf("%s Credential=%s/%s, SignedHeaders=%s, Signature=%s",
		sigV4Algorithm, creds.AccessKeyID, scope, signedHeaders, signature)
	req.Header.Set("Authorization", authHeader)
}

// presignGetV4 returns a SigV4 query-authenticated GET URL valid for ttl.
func presignGetV4(
	targetURL *url.URL,
	creds s3Credentials,
	region string,
	ttl time.Duration,
	extraQuery url.Values,
	now time.Time,
) string {
	u := *targetURL
	utc := now.UTC()
	amzDate := utc.Format("20060102T150405Z")
	dateStamp := utc.Format("20060102")
	expiresSec := int64(ttl / time.Second)
	if expiresSec < 1 {
		expiresSec = 1
	}

	host := canonicalHost(u.Scheme, u.Host)
	scope := fmt.Sprintf("%s/%s/%s/aws4_request", dateStamp, region, sigV4ServiceS3)

	q := url.Values{}
	for k, vals := range extraQuery {
		for _, v := range vals {
			q.Add(k, v)
		}
	}
	q.Set("X-Amz-Algorithm", sigV4Algorithm)
	q.Set("X-Amz-Credential", creds.AccessKeyID+"/"+scope)
	q.Set("X-Amz-Date", amzDate)
	q.Set("X-Amz-Expires", strconv.FormatInt(expiresSec, 10))
	q.Set("X-Amz-SignedHeaders", "host")
	if creds.SessionToken != "" {
		q.Set("X-Amz-Security-Token", creds.SessionToken)
	}

	uriPath := u.Path
	if uriPath == "" {
		uriPath = "/"
	}
	canonURI := awsURIEncode(uriPath, false)
	canonQuery := canonicalQueryString(q)
	canonicalReq := strings.Join([]string{
		http.MethodGet,
		canonURI,
		canonQuery,
		"host:" + host + "\n",
		"host",
		unsignedPayload,
	}, "\n")

	stringToSign := strings.Join([]string{
		sigV4Algorithm,
		amzDate,
		scope,
		sha256HexBytes([]byte(canonicalReq)),
	}, "\n")

	signingKey := deriveSigningKey(creds.SecretAccessKey, dateStamp, region, sigV4ServiceS3)
	signature := hex.EncodeToString(hmacSHA256(signingKey, stringToSign))

	u.RawPath = canonURI
	u.RawQuery = canonQuery + "&X-Amz-Signature=" + signature
	return u.String()
}
