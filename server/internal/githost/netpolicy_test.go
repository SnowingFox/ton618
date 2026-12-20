package githost

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func TestDialPolicyBlocksPrivateByDefaultAndAllowsAllowlisted(t *testing.T) {
	// Default policy must refuse connecting to loopback httptest server (SSRF protection).
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	defaultClient := (DialPolicy{}).NewHTTPClient("127.0.0.1", 3*time.Second)
	if _, err := defaultClient.Get(srv.URL); err == nil {
		t.Fatalf("default DialPolicy allowed loopback connection to %s", srv.URL)
	}

	// Even when a host is in AllowPrivateHosts, loopback and cloud metadata remain blocked.
	privPolicy := DialPolicy{AllowPrivateHosts: ParseAllowPrivateHosts("git.example.org, .scm.example.net")}
	if !privPolicy.AllowsPrivateHost("git.example.org") {
		t.Fatal("expected exact allowlisted host to match")
	}
	if !privPolicy.AllowsPrivateHost("gitlab.scm.example.net:8443") {
		t.Fatal("expected suffix allowlisted host with port to match")
	}
	if privPolicy.AllowsPrivateHost("other.example.com") {
		t.Fatal("unexpected match for non-allowlisted host")
	}
	if isAllowedPrivateOrPublic(netip.MustParseAddr("127.0.0.1")) {
		t.Fatal("loopback IPv4 must never be allowed")
	}
	if isAllowedPrivateOrPublic(netip.MustParseAddr("::1")) {
		t.Fatal("loopback IPv6 must never be allowed")
	}
	if isAllowedPrivateOrPublic(netip.MustParseAddr("169.254.169.254")) {
		t.Fatal("cloud metadata IP must never be allowed")
	}
	if !isAllowedPrivateOrPublic(netip.MustParseAddr("10.1.2.3")) {
		t.Fatal("RFC1918 10.0.0.0/8 should be allowed for allowlisted private hosts")
	}
	if !isAllowedPrivateOrPublic(netip.MustParseAddr("192.168.10.5")) {
		t.Fatal("RFC1918 192.168.0.0/16 should be allowed for allowlisted private hosts")
	}
	if !isAllowedPrivateOrPublic(netip.MustParseAddr("100.64.10.5")) {
		t.Fatal("CGNAT 100.64.0.0/10 should be allowed for allowlisted private hosts")
	}
}

func TestDialPolicyRefusesCrossHostRedirects(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer other.Close()

	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/steal", http.StatusFound)
	}))
	defer redirector.Close()

	client := (DialPolicy{AllowAllForTests: true}).NewHTTPClient(strings.TrimPrefix(redirector.URL, "http://"), 3*time.Second)
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, redirector.URL+"/start", nil)
	if _, err := client.Do(req); err == nil || !strings.Contains(err.Error(), "cross-host redirect") {
		t.Fatalf("expected cross-host redirect error, got %v", err)
	}

	// Non-test policy must refuse HTTPS→HTTP downgrade and same-host port pivot.
	prodClient := (DialPolicy{}).NewHTTPClient("git.example.org", 3*time.Second)
	downgradeReq, _ := http.NewRequest(http.MethodGet, "http://git.example.org/api/v4/user", nil)
	if err := prodClient.CheckRedirect(downgradeReq, []*http.Request{downgradeReq}); err == nil || !strings.Contains(err.Error(), "scheme downgrade") {
		t.Fatalf("expected scheme downgrade refusal, got %v", err)
	}
	portPivotReq, _ := http.NewRequest(http.MethodGet, "https://git.example.org:6379/api/v4/user", nil)
	if err := prodClient.CheckRedirect(portPivotReq, []*http.Request{portPivotReq}); err == nil || !strings.Contains(err.Error(), "cross-host redirect") {
		t.Fatalf("expected port pivot refusal, got %v", err)
	}
	samePortReq, _ := http.NewRequest(http.MethodGet, "https://git.example.org:443/api/v4/user", nil)
	if err := prodClient.CheckRedirect(samePortReq, []*http.Request{samePortReq}); err != nil {
		t.Fatalf("expected explicit :443 on same https host to pass, got %v", err)
	}
}
