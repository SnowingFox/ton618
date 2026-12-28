package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/kv"
)

func TestMintDesktopAuthRedirectRespectsDesktopProtocol(t *testing.T) {
	ctx := context.Background()

	cases := []struct {
		name     string
		protocol string
		want     string
		wantErr  bool
	}{
		{name: "default empty", protocol: "", want: "ton618"},
		{name: "custom scheme", protocol: "ton618-custom", want: "ton618-custom"},
		{name: "mixed case custom", protocol: "Acme-Desktop+1", want: "acme-desktop+1"},
		{name: "rejects javascript", protocol: "javascript", wantErr: true},
		{name: "rejects https", protocol: "https", wantErr: true},
		{name: "rejects http", protocol: "http", wantErr: true},
		{name: "rejects file", protocol: "file", wantErr: true},
		{name: "rejects data", protocol: "data", wantErr: true},
		{name: "rejects slash", protocol: "ton618://evil", wantErr: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := &Server{
				cfg: config.Config{DesktopProtocol: tc.protocol},
				kv:  kv.NewMemory(),
			}
			link, err := s.mintDesktopAuthRedirect(ctx, "sso", "u-1", "ws-1", "nonce-12345678")
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error for protocol %q, got link %q", tc.protocol, link)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			u, err := url.Parse(link)
			if err != nil {
				t.Fatalf("parse minted link %q: %v", link, err)
			}
			if u.Scheme != tc.want || u.Host != "auth" || u.Path != "/callback" {
				t.Fatalf("unexpected link %q (scheme=%q host=%q path=%q)", link, u.Scheme, u.Host, u.Path)
			}
			if u.Query().Get("nonce") != "nonce-12345678" || u.Query().Get("code") == "" {
				t.Fatalf("missing code or nonce in %q", link)
			}
		})
	}
}

func TestDesktopDownloadReportsProtocol(t *testing.T) {
	for _, tc := range []struct {
		cfgProto string
		want     string
	}{
		{"", "ton618"},
		{"ton618-custom", "ton618-custom"},
	} {
		s := &Server{cfg: config.Config{
			DesktopProtocol:    tc.cfgProto,
			DesktopRelease:     config.DefaultDesktopRelease,
			DesktopReleaseRepo: config.DefaultDesktopReleaseRepo,
		}}
		req := httptest.NewRequest(http.MethodGet, "https://example.test/api/desktop/download", nil)
		rec := httptest.NewRecorder()
		s.handleDesktopDownload(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
		var info DesktopDownloadInfo
		if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if info.Protocol != tc.want {
			t.Fatalf("cfgProto=%q: info.Protocol=%q, want %q", tc.cfgProto, info.Protocol, tc.want)
		}
	}
}
