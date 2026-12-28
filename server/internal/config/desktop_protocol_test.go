package config_test

import (
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/config"
)

func TestValidateDesktopProtocol(t *testing.T) {
	valid := []struct {
		in   string
		want string
	}{
		{"", "ton618"},
		{"   ", "ton618"},
		{"ton618", "ton618"},
		{"TON618", "ton618"},
		{"ton618-custom", "ton618-custom"},
		{"  Acme-App+dev.1  ", "acme-app+dev.1"},
		{"a" + strings.Repeat("b", 63), "a" + strings.Repeat("b", 63)},
	}
	for _, tc := range valid {
		got, err := config.ValidateDesktopProtocol(tc.in)
		if err != nil {
			t.Errorf("ValidateDesktopProtocol(%q) unexpected error: %v", tc.in, err)
			continue
		}
		if got != tc.want {
			t.Errorf("ValidateDesktopProtocol(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	invalid := []string{
		"http",
		"https",
		"HTTPS",
		"ws",
		"wss",
		"javascript",
		"JavaScript",
		"vbscript",
		"file",
		"data",
		"blob",
		"about",
		"mailto",
		"tel",
		"ftp",
		"ftps",
		"chrome",
		"chrome-extension",
		"devtools",
		"view-source",
		"1ton618",
		"-ton618",
		"ton618_custom",
		"ton618://",
		"ton618:foo",
		"ton618/auth",
		"ton618 custom",
		"ton618\ncustom",
		"a" + strings.Repeat("b", 64),
	}
	for _, raw := range invalid {
		if got, err := config.ValidateDesktopProtocol(raw); err == nil {
			t.Errorf("ValidateDesktopProtocol(%q) = %q, want error", raw, got)
		}
	}
}

func TestLoadDesktopProtocolFromEnv(t *testing.T) {
	t.Setenv("TON618_DESKTOP_PROTOCOL", "")
	cfg := config.Load()
	if err := cfg.DesktopProtocolError(); err != nil {
		t.Fatalf("empty env should be valid, got %v", err)
	}
	if got := cfg.EffectiveDesktopProtocol(); got != "ton618" {
		t.Fatalf("default EffectiveDesktopProtocol = %q, want ton618", got)
	}

	t.Setenv("TON618_DESKTOP_PROTOCOL", "  TON618-Custom ")
	cfg = config.Load()
	if err := cfg.DesktopProtocolError(); err != nil {
		t.Fatalf("custom env should be valid, got %v", err)
	}
	if got := cfg.EffectiveDesktopProtocol(); got != "ton618-custom" {
		t.Fatalf("custom EffectiveDesktopProtocol = %q, want ton618-custom", got)
	}

	t.Setenv("TON618_DESKTOP_PROTOCOL", "javascript")
	cfg = config.Load()
	if err := cfg.DesktopProtocolError(); err == nil {
		t.Fatal("javascript scheme must fail DesktopProtocolError")
	}
	if got := cfg.EffectiveDesktopProtocol(); got != "ton618" {
		t.Fatalf("invalid EffectiveDesktopProtocol fallback = %q, want ton618", got)
	}
}
