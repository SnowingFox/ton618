package memory

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/bothome"
	"github.com/SnowingFox/ton618/server/internal/hiddentoken"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func TestDetectSecretRejectsCredentials(t *testing.T) {
	cases := []struct {
		name  string
		input string
	}{
		{"anthropic key", "Use sk-" + "ant-api03-abcdefghijklmnopqrstuvwxyz123456 for prod"},
		{"openai key", "Key is sk-" + "proj-abcdefghijklmnopqrstuvwxyz1234567890"},
		{"github pat", "Token ghp" + "_abcdefghijklmnopqrstuvwxyz1234567890"},
		{"github fine-grained", "Token github" + "_pat_11ABCDEFGH0123456789_abcdefghijklmnop"},
		{"aws access key", "AWS_ACCESS_KEY_ID AKIA" + "IOSFODNN7EXAMPLE"},
		{"slack bot token", "Slack xox" + "b-123456789012-1234567890123-abcdefghijklmnopqrstuvwx"},
		{"google api key", "AIza" + "SyDaGmWKa4JsXZ-HjGw7ISLn_3namBGewQe"},
		{"pem private key", "-----BEGIN " + "RSA PRIVATE KEY-----\nMIIEpAIBAAKCAQEA"},
		{"jwt", "eyJ" + "hbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.dozjgNryP4J3jVmNHl0w5N_XgL0n3I9PlFUP0THsR8U"},
		{"bearer header", "Authorization: Bearer supersecretvalue1234567890"},
		{"password assignment", "db password=SuperSecretProdPass123!"},
		{"api key assignment", "api_key: myrealproductionkey99887766"},
		{"prefixed env api key", "OPENAI_API_KEY=realproductionkey99887766"},
		{"prefixed env token", "GITHUB_TOKEN=realtokenvalue99887766"},
		{"url creds", "Connect via postgres://admin:s3cr3tPr0dPass@db.prod.internal:5432/app"},
		{"ton618 token", "ton618" + "_tok_abcdef0123456789xyz"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reason, found := DetectSecret(tc.input)
			if !found || reason == "" {
				t.Fatalf("expected secret detection for %q", tc.name)
			}
			_, _, err := ValidateEntry(strings.ReplaceAll(tc.input, "\n", " "), "")
			if !errors.Is(err, ErrSecretDetected) {
				t.Fatalf("expected ErrSecretDetected, got %v", err)
			}
		})
	}
}

func TestDetectSecretAllowsNormalEngineeringNotes(t *testing.T) {
	safe := []string{
		"Always run `make test-go` against a throwaway ton618_test_* DB, never the live ton618 DB.",
		"Owner prefers concise PR summaries with screenshots uploaded to renders/.",
		"Decision: reuse @ton618/ui Button variants instead of hand-rolled HTML buttons.",
		"Migrations 068 and 069 are reserved by PR #184; use 070 next.",
		"Local dev DSN example: postgres://ton618:ton618@127.0.0.1:5438/ton618_test_local?sslmode=disable",
		"Pass API_KEY=<your_api_key> via environment variable, never hardcode it.",
		"Never store password=changeme or real credentials in memory.",
		"Production deploys go through deploy/lighthouse/deploy.sh with zero-downtime reload.",
	}
	for _, text := range safe {
		if reason, found := DetectSecret(text); found {
			t.Fatalf("unexpected false positive (%s) for %q", reason, text)
		}
		if _, _, err := ValidateEntry(text, ""); err != nil {
			t.Fatalf("ValidateEntry rejected safe line %q: %v", text, err)
		}
	}
}

func TestValidateEntryChecksDetailForSecrets(t *testing.T) {
	_, _, err := ValidateEntry("Billing webhook notes", "Use secret:\n\nAuthorization: Bearer realtokenvalue9876543210")
	if !errors.Is(err, ErrSecretDetected) {
		t.Fatalf("expected ErrSecretDetected in detail, got %v", err)
	}
	if _, _, err := ValidateEntry("line one\nline two", ""); err == nil {
		t.Fatalf("expected error on multi-line summary text")
	}
}

func TestParseLegacyMemoryMD(t *testing.T) {
	raw := strings.Join([]string{
		"# Memory",
		"",
		bothome.MemorySeedIntro,
		"",
		"- 2026-12-10 Owner releases on Tuesdays",
		"- 2026-12-11 [decision] [pinned] Postgres is the durable source of truth",
		"- 2026-12-11 [convention] Use conventional commit titles",
		"- 2026-12-12 owner releases on tuesdays", // duplicate case-insensitively
		"- 2026-12-13 Leaked token ghp" + "_abcdefghijklmnopqrstuvwxyz1234567890",
		"```",
		"- 2026-12-14 inside code fence should be ignored",
		"```",
		"* Undated bullet fact",
	}, "\n")

	lines := ParseLegacyMemoryMD(raw)
	if len(lines) != 4 {
		t.Fatalf("got %d parsed lines, want 4: %+v", len(lines), lines)
	}
	if lines[0].Text != "Owner releases on Tuesdays" || lines[0].Kind != protocol.MemoryKindFact || lines[0].CreatedAt.Format("2006-01-02") != "2026-12-10" {
		t.Fatalf("unexpected line[0]: %+v", lines[0])
	}
	if !lines[1].Pinned || lines[1].Kind != protocol.MemoryKindDecision || lines[1].Text != "Postgres is the durable source of truth" {
		t.Fatalf("unexpected line[1]: %+v", lines[1])
	}
	if lines[2].Kind != protocol.MemoryKindConvention {
		t.Fatalf("unexpected line[2]: %+v", lines[2])
	}
	if lines[3].Text != "Undated bullet fact" || !lines[3].CreatedAt.IsZero() {
		t.Fatalf("unexpected line[3]: %+v", lines[3])
	}
}

func TestRenderMirrorMarkdownRoundTrip(t *testing.T) {
	entries := []protocol.CaptainMemory{
		{
			ID:        "mem-1",
			Kind:      protocol.MemoryKindDecision,
			Text:      "Ship behind a feature flag first",
			Pinned:    true,
			CreatedAt: "2026-12-20T10:00:00Z",
			UpdatedAt: "2026-12-20T10:00:00Z",
		},
		{
			ID:        "mem-2",
			Kind:      protocol.MemoryKindFact,
			Text:      "Staging resets nightly at 03:00 UTC",
			CreatedAt: "2026-12-19T10:00:00Z",
			UpdatedAt: "2026-12-19T10:00:00Z",
		},
		{
			ID:        "mem-3",
			Kind:      protocol.MemoryKindLearning,
			Text:      "Archived note must stay out of mirror",
			Archived:  true,
			CreatedAt: "2026-12-18T10:00:00Z",
			UpdatedAt: "2026-12-18T10:00:00Z",
		},
	}
	md := RenderMirrorMarkdown(entries)
	if strings.Contains(md, "Archived note") {
		t.Fatalf("mirror must omit archived entries:\n%s", md)
	}
	parsed := ParseLegacyMemoryMD(md)
	if len(parsed) != 2 {
		t.Fatalf("round-trip parsed %d items, want 2: %+v", len(parsed), parsed)
	}
	if !parsed[0].Pinned || parsed[0].Kind != protocol.MemoryKindDecision || parsed[0].Text != entries[0].Text {
		t.Fatalf("round-trip item 0 mismatch: %+v", parsed[0])
	}
	if parsed[1].Kind != protocol.MemoryKindFact || parsed[1].Text != entries[1].Text {
		t.Fatalf("round-trip item 1 mismatch: %+v", parsed[1])
	}
}

func TestFormatPreamblePrioritizesPinnedAndEnforcesBudget(t *testing.T) {
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	var entries []protocol.CaptainMemory
	// Older pinned entry must beat newer unpinned entries.
	entries = append(entries, protocol.CaptainMemory{
		ID:        "pin-old-12345678",
		Kind:      protocol.MemoryKindDecision,
		Text:      "Pinned architecture decision",
		Detail:    "Longer rationale markdown",
		Pinned:    true,
		CreatedAt: base.Format(time.RFC3339),
		UpdatedAt: base.Format(time.RFC3339),
	})
	// Archived pinned entry must never be injected.
	entries = append(entries, protocol.CaptainMemory{
		ID:        "arch-1",
		Kind:      protocol.MemoryKindDecision,
		Text:      "Retired decision",
		Pinned:    true,
		Archived:  true,
		CreatedAt: base.Add(48 * time.Hour).Format(time.RFC3339),
		UpdatedAt: base.Add(48 * time.Hour).Format(time.RFC3339),
	})
	for i := 1; i <= 10; i++ {
		ts := base.Add(time.Duration(i) * 24 * time.Hour).Format(time.RFC3339)
		entries = append(entries, protocol.CaptainMemory{
			ID:        fmt.Sprintf("unpin-%02d", i),
			Kind:      protocol.MemoryKindLearning,
			Text:      fmt.Sprintf("Learning item %02d with enough text to occupy budget cleanly", i),
			CreatedAt: ts,
			UpdatedAt: ts,
		})
	}

	out, included, omitted := FormatPreamble(entries, PreambleBudget{MaxChars: 420, MaxEntries: 10})
	if included < 2 || omitted == 0 {
		t.Fatalf("expected budgeted truncation, got included=%d omitted=%d:\n%s", included, omitted, out)
	}
	if len(out) > 420 {
		t.Fatalf("output exceeded budget: len=%d > 420:\n%s", len(out), out)
	}
	lines := strings.Split(out, "\n")
	if !strings.Contains(lines[0], "[pinned] [decision]") || !strings.Contains(lines[0], "Pinned architecture decision") {
		t.Fatalf("pinned entry must appear first, got %q", lines[0])
	}
	if !strings.Contains(lines[0], "ton memory show pin-old-") {
		t.Fatalf("expected detail hint with short id, got %q", lines[0])
	}
	if !strings.Contains(lines[1], "Learning item 10") {
		t.Fatalf("newest unpinned entry must appear second, got %q", lines[1])
	}
	if strings.Contains(out, "Retired decision") {
		t.Fatalf("archived entry leaked into preamble:\n%s", out)
	}
	if !strings.Contains(out, fmt.Sprintf("(%d more memory", omitted)) {
		t.Fatalf("missing omission footer for %d omitted entries:\n%s", omitted, out)
	}

	// MaxEntries cap independently enforced, and exact totalActive overrides slice length.
	_, inc2, om2 := FormatPreamble(entries, PreambleBudget{MaxChars: 20000, MaxEntries: 3})
	if inc2 != 3 || om2 != 8 {
		t.Fatalf("MaxEntries=3 got included=%d omitted=%d, want 3/8", inc2, om2)
	}
	outTotal, inc3, om3 := FormatPreambleWithTotal(entries, 750, PreambleBudget{MaxChars: 20000, MaxEntries: 3})
	if inc3 != 3 || om3 != 747 || !strings.Contains(outTotal, "(747 more memory entries") {
		t.Fatalf("FormatPreambleWithTotal(750) got inc=%d om=%d:\n%s", inc3, om3, outTotal)
	}
}

func TestOurOwnTokensAreSecrets(t *testing.T) {
	hiddentoken.Add(hiddentoken.Format{Prefix: "ton_xx_", Chars: hiddentoken.AlphaNumeric, Min: 43})
	if _, _, err := ValidateEntry("use ton_xx_"+strings.Repeat("a", 43), ""); !errors.Is(err, ErrSecretDetected) {
		t.Errorf("a token: %v", err)
	}
	if _, _, err := ValidateEntry("API keys start with ton_xx_, the list shows ton_xx_ab12cd", ""); err != nil {
		t.Errorf("a prefix: %v", err)
	}
}
