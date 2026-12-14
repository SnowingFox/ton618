package protocol

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestMaskSecret(t *testing.T) {
	cases := map[string]string{
		"":                           "",
		"short":                      SecretMaskPrefix,
		"Bearer sk-abcdefghijklwxyz": SecretMaskPrefix + "wxyz",
		SecretMaskPrefix + "wxyz":    SecretMaskPrefix + "wxyz", // idempotent
	}
	for in, want := range cases {
		if got := MaskSecret(in); got != want {
			t.Errorf("MaskSecret(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestMergeSecretMap(t *testing.T) {
	stored := map[string]string{"Authorization": "Bearer sk-abcdefghijklwxyz", "X-Org": "acme-12345678"}
	masked := MaskSecretMap(stored)

	got, err := MergeSecretMap(stored, masked)
	if err != nil || got["Authorization"] != stored["Authorization"] || got["X-Org"] != stored["X-Org"] {
		t.Fatalf("unchanged masked values must keep stored ones: %v %v", got, err)
	}
	got, err = MergeSecretMap(stored, map[string]string{"Authorization": "Bearer new", "X-New": "v"})
	if err != nil || got["Authorization"] != "Bearer new" || got["X-New"] != "v" || len(got) != 2 {
		t.Fatalf("new values replace, omitted names are removed: %v %v", got, err)
	}
	// A mask under another name (or a forged mask) never borrows a stored value.
	if _, err := MergeSecretMap(stored, map[string]string{"X-Leak": masked["Authorization"]}); err == nil {
		t.Fatal("a masked value under a new name must be refused")
	}
	if _, err := MergeSecretMap(stored, map[string]string{"Authorization": SecretMaskPrefix + "zzzz"}); err == nil {
		t.Fatal("a masked value that doesn't match the stored one must be refused")
	}
	if got, err := MergeSecretMap(stored, nil); err != nil || got != nil {
		t.Fatalf("nil edit means no headers: %v %v", got, err)
	}
}

func TestSameOrigin(t *testing.T) {
	yes := [][2]string{
		{"https://api.example.com/v1", "https://API.example.com/other"},
		{"https://api.example.com", "https://api.example.com:443/v1"},
		{"http://h:8080/a", "http://h:8080/b"},
	}
	no := [][2]string{
		{"https://api.example.com", "http://api.example.com"},
		{"https://api.example.com", "https://evil.example.com"},
		{"https://api.example.com", "https://api.example.com:8443"},
		{"https://api.example.com", ""},
		{"https://api.example.com", "https://api.example.com.evil.io"},
	}
	for _, c := range yes {
		if !SameOrigin(c[0], c[1]) {
			t.Errorf("SameOrigin(%q, %q) = false", c[0], c[1])
		}
	}
	for _, c := range no {
		if SameOrigin(c[0], c[1]) {
			t.Errorf("SameOrigin(%q, %q) = true", c[0], c[1])
		}
	}
}

// Every client-facing JSON form of these types masks secret values (TON-108).
func TestSecretFieldsAreMaskedInJSON(t *testing.T) {
	const secret = "sk-REVIEW-FAKE-HEADER-SECRET"
	values := []any{
		ProviderConfig{ID: "p", APIKey: secret, Headers: map[string]string{"Authorization": "Bearer " + secret}},
		MCPServer{ID: "m", Env: map[string]string{"LINEAR_API_KEY": secret}, Headers: map[string]string{"Authorization": secret}},
		ExecutionTarget{ID: "t", Env: map[string]string{"GITHUB_TOKEN": secret}},
		&ExecutionTarget{ID: "t", Env: map[string]string{"GITHUB_TOKEN": secret}},
		WorkspaceEvent{Type: "target.status", Target: &ExecutionTarget{ID: "t", Env: map[string]string{"K": secret}}},
		BootstrapResponse{
			Targets:   []ExecutionTarget{{ID: "t", Env: map[string]string{"K": secret}}},
			Providers: []ProviderConfig{{ID: "p", Headers: map[string]string{"api-key": secret}}},
		},
	}
	for _, v := range values {
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatalf("marshal %T: %v", v, err)
		}
		if strings.Contains(string(raw), "REVIEW-FAKE") {
			t.Fatalf("%T leaks a secret: %s", v, raw)
		}
		if !strings.Contains(string(raw), SecretMaskPrefix) {
			t.Fatalf("%T should carry masked values: %s", v, raw)
		}
	}
	// Names stay readable so the UI can list them.
	raw, _ := json.Marshal(MCPServer{ID: "m", Env: map[string]string{"LINEAR_API_KEY": secret}})
	if !strings.Contains(string(raw), "LINEAR_API_KEY") || !strings.Contains(string(raw), SecretMaskPrefix+"CRET") {
		t.Fatalf("names and last four characters should be visible: %s", raw)
	}
}
