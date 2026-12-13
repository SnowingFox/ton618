package gatewayapi

import (
	"strings"
	"testing"
	"time"
)

var testKey = []byte("0123456789abcdef0123456789abcdef")

func TestPrincipalRoundTrip(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	p := Principal{WorkspaceID: "ws1", UserID: "u1", Tier: TierShared, RequestID: "gwr_1", Expires: now.Add(PrincipalTTL).Unix()}
	tok, err := SignPrincipal(p, testKey)
	if err != nil {
		t.Fatal(err)
	}
	got, err := VerifyPrincipal(tok, testKey, now)
	if err != nil || got != p {
		t.Fatalf("verify = %+v, %v", got, err)
	}
}

func TestPrincipalRejectsTamperingExpiryAndWrongKey(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	p := Principal{WorkspaceID: "ws1", UserID: "u1", Tier: TierShared, RequestID: "gwr_1", Expires: now.Add(PrincipalTTL).Unix()}
	tok, _ := SignPrincipal(p, testKey)

	// Upgrade the tier to owner by editing the payload: the signature no longer matches.
	forged := p
	forged.Tier = TierOwner
	forgedTok, _ := SignPrincipal(forged, []byte("another-key-another-key-another!"))
	payload, _, _ := strings.Cut(forgedTok, ".")
	_, sig, _ := strings.Cut(tok, ".")
	if _, err := VerifyPrincipal(payload+"."+sig, testKey, now); err != ErrPrincipalInvalid {
		t.Fatalf("tampered tier accepted: %v", err)
	}
	if _, err := VerifyPrincipal(tok, []byte("wrong-key-wrong-key-wrong-key-00"), now); err != ErrPrincipalInvalid {
		t.Fatalf("wrong key accepted: %v", err)
	}
	if _, err := VerifyPrincipal(tok, testKey, now.Add(2*PrincipalTTL)); err != ErrPrincipalExpired {
		t.Fatalf("expired accepted: %v", err)
	}
	if _, err := VerifyPrincipal("", testKey, now); err != ErrPrincipalMissing {
		t.Fatalf("missing: %v", err)
	}
	if _, err := SignPrincipal(Principal{WorkspaceID: "ws", RequestID: "r", Tier: "admin"}, testKey); err == nil {
		t.Fatal("unknown tier signed")
	}
}
