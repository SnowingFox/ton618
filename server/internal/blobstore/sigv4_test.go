package blobstore

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

// TestSigV4OfficialAWSExampleVector verifies our SigV4 implementation against the official
// Amazon S3 Signature Version 4 test vectors (GET Object + Presigned URL).
func TestSigV4OfficialAWSExampleVector(t *testing.T) {
	creds := s3Credentials{
		AccessKeyID:     "AKIAIOSFODNN7EXAMPLE",
		SecretAccessKey: "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY",
	}
	fixedNow := time.Date(2013, 5, 24, 0, 0, 0, 0, time.UTC)

	// 1. Official AWS S3 Presigned GET vector:
	// https://docs.aws.amazon.com/AmazonS3/latest/API/sigv4-query-string-auth.html
	target, _ := url.Parse("https://examplebucket.s3.amazonaws.com/test.txt")
	presigned := presignGetV4(target, creds, "us-east-1", 86400*time.Second, nil, fixedNow)
	wantSig := "aeeed9bbccd4d02ee5c0109b86d86835f995330da4c265957d157751f604d404"
	if !strings.HasSuffix(presigned, "&X-Amz-Signature="+wantSig) {
		t.Fatalf("presigned GET signature mismatch:\ngot:  %s\nwant suffix: &X-Amz-Signature=%s", presigned, wantSig)
	}

	// 2. Header signing vector (GET /test.txt with Range: bytes=0-9).
	req, err := http.NewRequest(http.MethodGet, "https://examplebucket.s3.amazonaws.com/test.txt", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Range", "bytes=0-9")
	signRequestV4(req, creds, "us-east-1", emptyPayloadSHA256, fixedNow)
	wantHeaderSig := "f0e8bdb87c964420e857bd35b5d6ed310bd44f0170aba48dd91039c6036bdb41"
	gotAuth := req.Header.Get("Authorization")
	if !strings.Contains(gotAuth, "Signature="+wantHeaderSig) {
		t.Fatalf("header SigV4 mismatch:\ngot:  %s\nwant Signature=%s", gotAuth, wantHeaderSig)
	}
}

func TestSigV4PresignResponseOverridesAndSessionToken(t *testing.T) {
	creds := s3Credentials{
		AccessKeyID:     "AKIAEXAMPLE",
		SecretAccessKey: "secret-example",
		SessionToken:    "tok+with/chars==",
	}
	fixedNow := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	target, _ := url.Parse("https://acct123.r2.cloudflarestorage.com/my-bucket/dir/my file.pdf")
	extra := url.Values{
		"response-content-disposition": {`attachment; filename="my file.pdf"`},
		"response-content-type":        {"application/octet-stream"},
	}
	signed := presignGetV4(target, creds, "auto", 5*time.Minute, extra, fixedNow)
	if strings.Contains(signed, "+") {
		t.Fatalf("presigned URL must RFC-3986 percent-encode spaces/pluses, got: %s", signed)
	}
	parsed, err := url.Parse(signed)
	if err != nil {
		t.Fatalf("url.Parse: %v", err)
	}
	q := parsed.Query()
	if q.Get("X-Amz-Security-Token") != creds.SessionToken {
		t.Fatalf("missing session token in presigned query: %q", q.Get("X-Amz-Security-Token"))
	}
	if q.Get("X-Amz-Expires") != "300" {
		t.Fatalf("X-Amz-Expires = %q, want 300", q.Get("X-Amz-Expires"))
	}
	if q.Get("response-content-disposition") != `attachment; filename="my file.pdf"` {
		t.Fatalf("response-content-disposition = %q", q.Get("response-content-disposition"))
	}
}
