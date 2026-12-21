package db

import (
	"encoding/base64"
	"testing"
	"time"
)

func TestIssueCursorRoundTripAndRejectsMalformed(t *testing.T) {
	c := IssueCursor{CreatedAt: time.Date(2026, 12, 22, 10, 0, 0, 123456789, time.UTC), Number: 42, ID: "3f6c0f8e-1a2b-4c3d-9e8f-001122334455"}
	got, err := DecodeIssueCursor(EncodeIssueCursor(c))
	if err != nil || !got.CreatedAt.Equal(c.CreatedAt) || got.Number != 42 || got.ID != c.ID {
		t.Fatalf("round trip = %+v, %v", got, err)
	}
	enc := func(s string) string { return base64.RawURLEncoding.EncodeToString([]byte(s)) }
	for _, bad := range []string{
		"!!!",                                // not base64
		enc("2026-12-22T10:00:00Z"),          // truncated: no number or id
		enc("2026-12-22T10:00:00Z|x|y"),      // number not an int
		enc("not-a-time|1|abc"),              // bad time
		enc("2026-12-22T10:00:00Z|1|"),       // empty id
		enc("2026-12-22T10:00:00Z|1|a\x00b"), // control byte in id
		enc("2026-12-22T10:00:00Z|1|a b"),    // space in id
	} {
		if _, err := DecodeIssueCursor(bad); err == nil {
			t.Fatalf("DecodeIssueCursor(%q) accepted a malformed cursor", bad)
		}
	}
}
