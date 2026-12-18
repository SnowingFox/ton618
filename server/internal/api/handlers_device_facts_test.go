package api

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TON-196: GET /api/devices/{nodeId}/facts gives the Add a device "connected" state the
// device's agent CLIs (from its target's last probe) and whether Magpie answers there. A
// personal device's facts are its owner's only; other people get 404, like the device list.
func TestDeviceFactsOwnerOnly(t *testing.T) {
	f := newJWTDeviceFixture(t)
	ctx := context.Background()

	dev, err := f.store.EnrollDesktopDevice(ctx, f.wsVictim.ID, f.victim.ID, "fp-ton196-"+randomHex(4), "device-t196"+randomHex(4), "Studio Mac", "studio.local", "darwin", "arm64")
	if err != nil {
		t.Fatalf("enroll: %v", err)
	}
	tgt, err := f.store.EnsureDeviceTarget(ctx, dev)
	if err != nil {
		t.Fatalf("target: %v", err)
	}

	path := "/api/devices/" + dev.NodeID + "/facts"
	rec := f.do(t, f.victimTok, "", http.MethodGet, path, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("owner facts: %d %s", rec.Code, rec.Body.String())
	}
	got := decodeBody[deviceFacts](t, rec)
	if got.NodeID != dev.NodeID || got.Online || got.Probed || got.Magpie || got.MagpieChecked || len(got.Agents) != 0 {
		t.Fatalf("fresh offline device facts = %+v, want offline, unprobed, no Magpie check", got)
	}
	// This fixture has no relay: the Magpie fact is never coming, so the client must not wait.
	if got.MagpieCheckable {
		t.Fatalf("magpieCheckable = true without a relay")
	}

	// A probe that found no CLIs still counts as probed (the UI stops saying "Checking").
	if _, err := f.store.UpdateTargetProbe(ctx, tgt.ID, protocol.TargetStatusOnline, "", []protocol.HarnessProbeInfo{}); err != nil {
		t.Fatalf("empty probe: %v", err)
	}
	if got := decodeBody[deviceFacts](t, f.do(t, f.victimTok, "", http.MethodGet, path, nil)); !got.Probed || len(got.Agents) != 0 {
		t.Fatalf("empty probe facts = %+v, want probed with no agents", got)
	}

	// After the probe that runs on connect: the CLIs it found, never paths or account labels.
	if _, err := f.store.UpdateTargetProbe(ctx, tgt.ID, protocol.TargetStatusOnline, "", []protocol.HarnessProbeInfo{
		{Harness: protocol.HarnessClaudeCode, Installed: true, Version: "2.1.0", AuthState: protocol.AuthStateSubscription, AccountLabel: "owner@example.com", Path: "/usr/local/bin/claude"},
		{Harness: protocol.HarnessCodex, Installed: false},
	}); err != nil {
		t.Fatalf("probe: %v", err)
	}
	rec = f.do(t, f.victimTok, "", http.MethodGet, path, nil)
	got = decodeBody[deviceFacts](t, rec)
	if !got.Probed || len(got.Agents) != 2 || got.Agents[0].Harness != protocol.HarnessClaudeCode || !got.Agents[0].Installed || got.Agents[0].Version != "2.1.0" || got.Agents[1].Installed {
		t.Fatalf("probed facts = %+v", got)
	}
	if body := rec.Body.String(); strings.Contains(body, "owner@example.com") || strings.Contains(body, "/usr/local/bin/claude") {
		t.Fatalf("facts leak account label or path: %s", body)
	}

	// Someone else (another workspace) and a teammate's view of a personal device: 404.
	if rec := f.do(t, f.malloryTok, "", http.MethodGet, path, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("another user's facts: %d, want 404", rec.Code)
	}
	if rec := f.do(t, "", "", http.MethodGet, path, nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous facts: %d, want 401", rec.Code)
	}
	if rec := f.do(t, f.victimTok, "", http.MethodGet, "/api/devices/device-missing/facts", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown device facts: %d, want 404", rec.Code)
	}
}

// TON-196: the sidebar's closed cards are per person, only known ids are kept, once each.
func TestPreferencesDismissedCards(t *testing.T) {
	f := newJWTDeviceFixture(t)

	rec := f.do(t, f.victimTok, "", http.MethodGet, "/api/preferences", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("get prefs: %d %s", rec.Code, rec.Body.String())
	}
	if got := decodeBody[protocol.UserPreferences](t, rec); got.DismissedCards == nil || len(got.DismissedCards) != 0 {
		t.Fatalf("new person dismissedCards = %#v, want []", got.DismissedCards)
	}

	rec = f.do(t, f.victimTok, "", http.MethodPatch, "/api/preferences", map[string]any{
		"dismissedCards": []string{"finish-setup", "bogus", "finish-setup", " magpie-guide "},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("patch prefs: %d %s", rec.Code, rec.Body.String())
	}
	got := decodeBody[protocol.UserPreferences](t, rec)
	if len(got.DismissedCards) != 2 || got.DismissedCards[0] != "finish-setup" || got.DismissedCards[1] != "magpie-guide" {
		t.Fatalf("dismissedCards = %#v, want [finish-setup magpie-guide]", got.DismissedCards)
	}

	// Another field's patch keeps the list; another person's list is untouched.
	rec = f.do(t, f.victimTok, "", http.MethodPatch, "/api/preferences", map[string]any{"themeMode": "dark"})
	if got := decodeBody[protocol.UserPreferences](t, rec); len(got.DismissedCards) != 2 || got.ThemeMode != "dark" {
		t.Fatalf("after theme patch: %+v", got)
	}
	rec = f.do(t, f.malloryTok, "", http.MethodGet, "/api/preferences", nil)
	if got := decodeBody[protocol.UserPreferences](t, rec); len(got.DismissedCards) != 0 {
		t.Fatalf("another person's dismissedCards = %#v, want []", got.DismissedCards)
	}

	if norm := db.NormalizeDismissedCards(nil); norm == nil || len(norm) != 0 {
		t.Fatalf("NormalizeDismissedCards(nil) = %#v, want []", norm)
	}
}
