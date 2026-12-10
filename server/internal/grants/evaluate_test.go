package grants

import (
	"bytes"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestEvaluateTable(t *testing.T) {
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	past, future := now.Add(-time.Hour), now.Add(time.Hour)
	ws := PrincipalRef{Type: PrincipalWorkspace, ID: "ws1"}
	thread := PrincipalRef{Type: PrincipalThread, ID: "th1"}
	machine := PrincipalRef{Type: PrincipalMachine, ID: "m1"}
	project := PrincipalRef{Type: PrincipalProject, ID: "p1"}
	implicit := &ImplicitGrant{Resource: "repo:*", Actions: []Action{ActionRead, ActionWrite}}
	g := func(id, ptype, pid, resource string, expires *time.Time, actions ...Action) Grant {
		return Grant{ID: id, WorkspaceID: "ws1", Connector: ConnectorGitHub, PrincipalType: ptype, PrincipalID: pid, Resource: resource, Actions: actions, ExpiresAt: expires}
	}

	cases := []struct {
		name       string
		principals []PrincipalRef
		resource   string
		action     Action
		grants     []Grant
		implicit   *ImplicitGrant
		allowed    bool
		grantID    string
		implicitOK bool
	}{
		{name: "implicit default allows write", principals: []PrincipalRef{thread, machine, ws}, resource: "repo:a/b", action: ActionWrite, implicit: implicit, allowed: true, implicitOK: true},
		{name: "implicit default has no admin", principals: []PrincipalRef{ws}, resource: "repo:a/b", action: ActionAdmin, implicit: implicit},
		{name: "no implicit and no grants denies", principals: []PrincipalRef{ws}, resource: "repo:a/b", action: ActionRead},
		{name: "implicit needs the workspace principal", principals: []PrincipalRef{machine}, resource: "repo:a/b", action: ActionRead, implicit: implicit},
		{name: "explicit grants replace the default", principals: []PrincipalRef{machine, ws}, resource: "repo:a/b", action: ActionRead, implicit: implicit,
			grants: []Grant{g("g1", PrincipalWorkspace, "*", "repo:other/*", nil, ActionRead)}},
		{name: "workspace glob grant", principals: []PrincipalRef{machine, ws}, resource: "repo:acme/api", action: ActionWrite, implicit: implicit,
			grants: []Grant{g("g1", PrincipalWorkspace, "*", "repo:acme/*", nil, ActionWrite)}, allowed: true, grantID: "g1"},
		{name: "write implies read", principals: []PrincipalRef{ws}, resource: "repo:acme/api", action: ActionRead,
			grants: []Grant{g("g1", PrincipalWorkspace, "ws1", "repo:acme/api", nil, ActionWrite)}, allowed: true, grantID: "g1"},
		{name: "read doesn't imply write", principals: []PrincipalRef{ws}, resource: "repo:acme/api", action: ActionWrite,
			grants: []Grant{g("g1", PrincipalWorkspace, "*", "*", nil, ActionRead)}},
		{name: "star resource", principals: []PrincipalRef{ws}, resource: "repo:x/y", action: ActionAdmin,
			grants: []Grant{g("g1", PrincipalWorkspace, "*", "*", nil, ActionAdmin)}, allowed: true, grantID: "g1"},
		{name: "most specific principal narrows", principals: []PrincipalRef{thread, machine, ws}, resource: "repo:acme/web", action: ActionWrite,
			grants: []Grant{
				g("broad", PrincipalWorkspace, "*", "repo:*", nil, ActionWrite),
				g("narrow", PrincipalMachine, "m1", "repo:acme/api", nil, ActionRead),
			}},
		{name: "most specific principal allows", principals: []PrincipalRef{thread, machine, ws}, resource: "repo:acme/api", action: ActionRead,
			grants: []Grant{
				g("broad", PrincipalWorkspace, "*", "repo:*", nil, ActionWrite),
				g("narrow", PrincipalMachine, "m1", "repo:acme/api", nil, ActionRead),
			}, allowed: true, grantID: "narrow"},
		{name: "thread beats machine", principals: []PrincipalRef{thread, machine, ws}, resource: "repo:acme/api", action: ActionWrite,
			grants: []Grant{
				g("m", PrincipalMachine, "m1", "repo:*", nil, ActionWrite),
				g("t", PrincipalThread, "th1", "repo:acme/*", nil, ActionWrite),
			}, allowed: true, grantID: "t"},
		{name: "other machine's grant doesn't apply", principals: []PrincipalRef{machine, ws}, resource: "repo:acme/api", action: ActionRead,
			grants: []Grant{
				g("other", PrincipalMachine, "m2", "repo:*", nil, ActionRead),
				g("ws", PrincipalWorkspace, "*", "repo:acme/*", nil, ActionRead),
			}, allowed: true, grantID: "ws"},
		{name: "project grant applies below thread", principals: []PrincipalRef{thread, project, ws}, resource: "repo:acme/api", action: ActionWrite,
			grants: []Grant{g("p", PrincipalProject, "p1", "repo:acme/api", nil, ActionWrite)}, allowed: true, grantID: "p"},
		{name: "expired grant skipped, next principal decides", principals: []PrincipalRef{machine, ws}, resource: "repo:acme/api", action: ActionWrite,
			grants: []Grant{
				g("expired", PrincipalMachine, "m1", "repo:*", &past, ActionWrite),
				g("ws", PrincipalWorkspace, "*", "repo:acme/*", nil, ActionWrite),
			}, allowed: true, grantID: "ws"},
		{name: "expired grants don't reopen the default", principals: []PrincipalRef{ws}, resource: "repo:acme/api", action: ActionRead, implicit: implicit,
			grants: []Grant{g("expired", PrincipalWorkspace, "*", "*", &past, ActionRead)}},
		{name: "unexpired grant", principals: []PrincipalRef{ws}, resource: "repo:acme/api", action: ActionRead,
			grants: []Grant{g("live", PrincipalWorkspace, "*", "*", &future, ActionRead)}, allowed: true, grantID: "live"},
		{name: "exact id preferred over wildcard id", principals: []PrincipalRef{machine, ws}, resource: "repo:acme/api", action: ActionRead,
			grants: []Grant{
				g("any", PrincipalMachine, "*", "repo:*", nil, ActionRead),
				g("mine", PrincipalMachine, "m1", "repo:*", nil, ActionRead),
			}, allowed: true, grantID: "mine"},
		{name: "case-insensitive resource", principals: []PrincipalRef{ws}, resource: "repo:Acme/API", action: ActionRead,
			grants: []Grant{g("g", PrincipalWorkspace, "*", "repo:acme/*", nil, ActionRead)}, allowed: true, grantID: "g"},
		{name: "unknown action", principals: []PrincipalRef{ws}, resource: "repo:a/b", action: "delete", implicit: implicit},
		{name: "other connector's grants ignored", principals: []PrincipalRef{ws}, resource: "repo:a/b", action: ActionRead, implicit: implicit,
			grants:  []Grant{{ID: "lark", WorkspaceID: "ws1", Connector: ConnectorLark, PrincipalType: PrincipalWorkspace, PrincipalID: "*", Resource: "*", Actions: []Action{ActionRead}}},
			allowed: true, implicitOK: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := Request{WorkspaceID: "ws1", Connector: ConnectorGitHub, Resource: tc.resource, Action: tc.action, Principals: tc.principals}
			d := Evaluate(req, tc.grants, tc.implicit, now)
			if d.Allowed != tc.allowed || d.GrantID != tc.grantID || d.Implicit != tc.implicitOK {
				t.Fatalf("got %+v", d)
			}
			if d.Reason == "" {
				t.Fatal("a decision always has a reason")
			}
		})
	}
}

func TestMatchResource(t *testing.T) {
	cases := []struct {
		pattern, resource string
		want              bool
	}{
		{"*", "repo:a/b", true},
		{"repo:*", "repo:a/b", true},
		{"repo:*", "chat:x", false},
		{"repo:a/*", "repo:a/b", true},
		{"repo:a/*", "repo:ab/c", false},
		{"repo:a/b", "repo:a/b", true},
		{"repo:a/b", "repo:a/bc", false},
		{"repo:*/infra", "repo:acme/infra", true},
		{"repo:*/infra", "repo:acme/infra-2", false},
		{"repo:a*b", "repo:axxb", true},
	}
	for _, tc := range cases {
		if got := MatchResource(tc.pattern, tc.resource); got != tc.want {
			t.Errorf("MatchResource(%q, %q) = %v, want %v", tc.pattern, tc.resource, got, tc.want)
		}
	}
}

func TestSortPrincipals(t *testing.T) {
	got := SortPrincipals([]PrincipalRef{
		{Type: PrincipalWorkspace, ID: "ws"}, {Type: PrincipalUser, ID: "u"}, {Type: "bogus", ID: "x"},
		{Type: PrincipalThread, ID: "t"}, {Type: PrincipalMachine, ID: "m"}, {Type: PrincipalThread, ID: "t"}, {Type: PrincipalProject, ID: ""},
	})
	var types []string
	for _, p := range got {
		types = append(types, p.Type)
	}
	if strings.Join(types, ",") != "thread,machine,user,workspace" {
		t.Fatalf("order = %v", types)
	}
}

func TestParseGitHubResource(t *testing.T) {
	ok := map[string]string{
		"repo:SnowingFox/ton618":                         "repo:SnowingFox/ton618",
		"SnowingFox/ton618":                              "repo:SnowingFox/ton618",
		"https://github.com/SnowingFox/ton618":           "repo:SnowingFox/ton618",
		"https://github.com/SnowingFox/ton618.git":       "repo:SnowingFox/ton618",
		"https://github.com/SnowingFox/ton618/":          "repo:SnowingFox/ton618",
		"https://GitHub.com/SnowingFox/ton618/tree/main": "repo:SnowingFox/ton618",
		"github.com/SnowingFox/ton618.git":               "repo:SnowingFox/ton618",
		"ssh://git@github.com/SnowingFox/ton618.git":     "repo:SnowingFox/ton618",
		"git@github.com:SnowingFox/ton618.git":           "repo:SnowingFox/ton618",
		"https://x-access-token@github.com/a/b.git":      "repo:a/b",
		"  owner/name.js  ":                              "repo:owner/name.js",
	}
	for in, want := range ok {
		got, err := ParseGitHubResource(in)
		if err != nil || got != want {
			t.Errorf("ParseGitHubResource(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "owner", "https://gitlab.com/a/b", "git@gitlab.com:a/b.git", "gitlab.com/a/b", "repo:a", "a/b c", "../x", "https://github.com/a"} {
		if got, err := ParseGitHubResource(bad); err == nil {
			t.Errorf("ParseGitHubResource(%q) = %q, want error", bad, got)
		}
	}
	gc := NewGitHubConnector(nil)
	patterns := map[string]string{
		"acme/*":                        "repo:acme/*",
		"github.com/acme/*":             "repo:acme/*",
		"https://github.com/*/infra":    "repo:*/infra",
		"git@github.com:acme/api-*.git": "repo:acme/api-*",
		"repo:*":                        "repo:*",
		"*":                             "*",
	}
	for in, want := range patterns {
		if got, err := gc.NormalizePattern(in); err != nil || got != want {
			t.Errorf("NormalizePattern(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"acme*", "https://gitlab.com/acme/*"} {
		if got, err := gc.NormalizePattern(bad); err == nil {
			t.Errorf("NormalizePattern(%q) = %q, want error", bad, got)
		}
	}
	if got, err := GitHubResourceFromCredentialRequest("https", "github.com", "SnowingFox/ton618.git"); err != nil || got != "repo:SnowingFox/ton618" {
		t.Fatalf("credential request: %q %v", got, err)
	}
	if _, err := GitHubResourceFromCredentialRequest("http", "github.com", "a/b"); err == nil {
		t.Fatal("http credential requests must be refused")
	}
	if _, err := GitHubResourceFromCredentialRequest("https", "evil.com", "a/b"); err == nil {
		t.Fatal("non-GitHub hosts must be refused")
	}
}

func TestSecretBoxRoundTrip(t *testing.T) {
	key := bytes.Repeat([]byte{7}, 32)
	box, err := NewSecretBox(key)
	if err != nil {
		t.Fatal(err)
	}
	secret := []byte("xoxb-very-secret")
	sealed, err := box.Seal(secret, []byte("ws/acct-1"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, secret) {
		t.Fatal("sealed value contains the plaintext")
	}
	again, _ := box.Seal(secret, []byte("ws/acct-1"))
	if bytes.Equal(sealed, again) {
		t.Fatal("two seals share a nonce")
	}
	plain, err := box.Open(sealed, []byte("ws/acct-1"))
	if err != nil || !bytes.Equal(plain, secret) {
		t.Fatalf("Open = %q, %v", plain, err)
	}
	if _, err := box.Open(sealed, []byte("ws/acct-2")); err != ErrSecretCorrupt {
		t.Fatalf("wrong aad: %v", err)
	}
	tampered := append([]byte(nil), sealed...)
	tampered[len(tampered)-1] ^= 1
	if _, err := box.Open(tampered, []byte("ws/acct-1")); err != ErrSecretCorrupt {
		t.Fatalf("tampered: %v", err)
	}
	other, _ := NewSecretBox(bytes.Repeat([]byte{8}, 32))
	if _, err := other.Open(sealed, []byte("ws/acct-1")); err != ErrSecretCorrupt {
		t.Fatalf("wrong key: %v", err)
	}
	if _, err := box.Open([]byte{1, 2, 3}, nil); err != ErrSecretCorrupt {
		t.Fatalf("short value: %v", err)
	}
	if _, err := NewSecretBox([]byte("short")); err == nil {
		t.Fatal("short key accepted")
	}
}

func TestSecretKeyMaterial(t *testing.T) {
	hexKey := strings.Repeat("ab", 32)
	if k := ParseSecretKey(hexKey); len(k) != 32 || k[0] != 0xab {
		t.Fatalf("hex key: %x", k)
	}
	raw := bytes.Repeat([]byte{3}, 32)
	if k := ParseSecretKey(base64.StdEncoding.EncodeToString(raw)); !bytes.Equal(k, raw) {
		t.Fatalf("base64 key: %x", k)
	}
	if k := ParseSecretKey("correct horse battery staple"); len(k) != 32 {
		t.Fatalf("passphrase key length %d", len(k))
	}

	path := filepath.Join(t.TempDir(), "nested", "secret.key")
	k1, err := LoadOrCreateSecretKey("", path)
	if err != nil || len(k1) != 32 {
		t.Fatalf("create: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("key file mode: %v %v", info.Mode(), err)
	}
	k2, err := LoadOrCreateSecretKey("", path)
	if err != nil || !bytes.Equal(k1, k2) {
		t.Fatalf("reload: %v", err)
	}
	if k3, err := LoadOrCreateSecretKey("passphrase", path); err != nil || bytes.Equal(k3, k1) {
		t.Fatalf("explicit material must win over the file: %v", err)
	}
	if err := os.WriteFile(path, []byte("garbage"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadOrCreateSecretKey("", path); err == nil {
		t.Fatal("corrupt key file accepted")
	}
}
