package db

import (
	"encoding/base64"
	"testing"
	"time"
)

func TestIssueCursorRoundTripAndRejectsMalformed(t *testing.T) {
	enc := func(s string) string { return base64.RawURLEncoding.EncodeToString([]byte(s)) }
	c := IssueCursor{CreatedAt: time.Date(2026, 12, 22, 10, 0, 0, 123456789, time.UTC), Number: 42, ID: "3f6c0f8e-1a2b-4c3d-9e8f-001122334455"}
	if max, err := DecodeIssueCursor(enc("2026-12-22T10:00:00Z|2147483647|abc")); err != nil || max.Number != 2147483647 {
		t.Fatalf("largest INTEGER number rejected: %+v %v", max, err)
	}
	got, err := DecodeIssueCursor(EncodeIssueCursor(c))
	if err != nil || !got.CreatedAt.Equal(c.CreatedAt) || got.Number != 42 || got.ID != c.ID {
		t.Fatalf("round trip = %+v, %v", got, err)
	}
	for _, bad := range []string{
		"!!!",                                       // not base64
		enc("2026-12-22T10:00:00Z"),                 // truncated: no number or id
		enc("2026-12-22T10:00:00Z|x|y"),             // number not an int
		enc("not-a-time|1|abc"),                     // bad time
		enc("2026-12-22T10:00:00Z|1|"),              // empty id
		enc("2026-12-22T10:00:00Z|1|a\x00b"),        // control byte in id
		enc("2026-12-22T10:00:00Z|1|a b"),           // space in id
		enc("2026-12-22T10:00:00Z|2147483648|abc"),  // above int32 (issues.number is INTEGER)
		enc("2026-12-22T10:00:00Z|-2147483649|abc"), // below int32
	} {
		if _, err := DecodeIssueCursor(bad); err == nil {
			t.Fatalf("DecodeIssueCursor(%q) accepted a malformed cursor", bad)
		}
	}
}
