package auth_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/sandbox/agentkey"
	"github.com/SnowingFox/ton618/server/internal/testdb"
)

// A sandbox's token works for the process that connects with it first, and for no other one (TON-436).
func TestSandboxTokenBelongsToOneProcess(t *testing.T) {
	ctx := t.Context()
	store, err := db.Open(ctx, testdb.DSN(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if err := store.SeedLocalDefaults(ctx); err != nil {
		t.Fatal(err)
	}
	sink := &auditSink{}
	server := func() *auth.Service {
		return auth.NewService(store, nil, config.Config{AuthMode: "jwt"}, auth.Options{Telemetry: sink})
	}
	svc := server()
	box := "sbx_" + uuid.NewString()[:8]
	nodeID := "sandbox-" + box
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM node_tokens WHERE node_id = ANY($1)`, []string{nodeID, "device-" + box})
	})
	issue := func() string {
		t.Helper()
		tok, err := svc.IssueSandboxNodeToken(ctx, "default", nodeID, box, 1, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}
	connect := func(s *auth.Service, tok, process string) error {
		r := httptest.NewRequest(http.MethodGet, "/ws/nodes", nil)
		r.Header.Set("Authorization", "Bearer "+tok)
		_, err := s.NodeAuthenticator()(r, node.RegisterPayload{NodeID: nodeID, Kind: "sandbox", MachineID: box, DaemonInstance: process})
		return err
	}
	live := func(want int, when string) {
		t.Helper()
		if n, err := svc.LiveNodeTokens(ctx, nodeID); err != nil || n != want {
			t.Errorf("%s: %d processes (%v), want %d", when, n, err, want)
		}
	}

	tok := issue()
	for _, s := range []*auth.Service{svc, svc, server()} { // after a lost connection, a wake and a restart of the server
		if err := connect(s, tok, "agent"); err != nil {
			t.Fatalf("the agent: %v", err)
		}
	}
	live(1, "only the agent")
	for _, process := range []string{"other", ""} {
		if err := connect(server(), tok, process); !errors.Is(err, auth.ErrOtherProcess) {
			t.Errorf("process %q got %v", process, err)
		}
	}
	if a := sink.audits[len(sink.audits)-1]; a.Action != "auth.denied" || a.Detail["kind"] != "sandbox" || a.Resource != "node:"+nodeID {
		t.Errorf("audit %+v", a)
	}
	live(2, "another one tried")
	if err := connect(svc, tok, "agent"); err != nil {
		t.Errorf("the agent after that: %v", err)
	}
	// Later attempts are refused as well, and are no reason to replace the agent.
	later := func(set string) {
		t.Helper()
		if _, err := store.Pool().Exec(ctx, `UPDATE node_tokens SET contested_at = NULL, `+set+` WHERE node_id = $1 AND revoked_at IS NULL`, nodeID); err != nil {
			t.Fatal(err)
		}
	}
	later(`bind_until = NOW() - INTERVAL '1 second'`)
	if err := connect(svc, tok, "other"); !errors.Is(err, auth.ErrOtherProcess) {
		t.Errorf("a later one got %v", err)
	}
	live(1, "a later one tried")
	if err := connect(svc, tok, "agent"); err != nil {
		t.Errorf("the agent after its first minutes: %v", err)
	}
	// Nobody took it in its time: a server that was stopped during a start.
	later(`bound_to = NULL`)
	if err := connect(svc, tok, "agent"); !errors.Is(err, auth.ErrOtherProcess) {
		t.Errorf("a token that waited too long: %v", err)
	}
	// From before this rule: the next connection decides, whenever it comes.
	later(`bind_until = NULL`)
	if err := connect(svc, tok, "agent"); err != nil {
		t.Errorf("a token from before: %v", err)
	}
	if err := connect(svc, tok, "other"); !errors.Is(err, auth.ErrOtherProcess) {
		t.Errorf("another process with a token from before: %v", err)
	}
	live(1, "a token from before")

	// A new agent gets a new token, and the old one is worth nothing for its own process either.
	if err := svc.RevokeNodeTokens(ctx, nodeID); err != nil {
		t.Fatal(err)
	}
	if err := connect(svc, tok, "agent"); !errors.Is(err, auth.ErrRevoked) {
		t.Errorf("a revoked token: %v", err)
	}
	tok = issue()
	live(1, "a new token")
	var in atomic.Int32
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			if connect(svc, tok, string(rune('a'+i))) == nil {
				in.Add(1)
			}
		})
	}
	wg.Wait()
	if in.Load() != 1 {
		t.Errorf("%d of 8 processes got in at once, want 1", in.Load())
	}

	// A paired computer starts its daemon again with the same token and a new id.
	device, err := svc.IssueNodeToken(ctx, "default", "device-"+box, "device", "", 0, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	for _, process := range []string{"one", "two"} {
		r := httptest.NewRequest(http.MethodGet, "/ws/nodes", nil)
		r.Header.Set("Authorization", "Bearer "+device)
		if _, err := svc.NodeAuthenticator()(r, node.RegisterPayload{DaemonInstance: process}); err != nil {
			t.Errorf("a computer, process %s: %v", process, err)
		}
	}
}

// A token that was made in the sandbox works like one from the server, and only for its own sandbox.
func TestAcceptSandboxToken(t *testing.T) {
	store := newMemStore()
	svc := auth.NewService(store, nil, config.Config{AuthMode: "jwt"}, auth.Options{})
	good := agentkey.Prefix + strings.Repeat("a", agentkey.RandomLen)
	for name, tc := range map[string]struct{ token, node, box string }{
		"too short":       {agentkey.Prefix + "abc", "sandbox-b1", "b1"},
		"another kind":    {"ton_tt_" + strings.Repeat("a", agentkey.RandomLen), "sandbox-b1", "b1"},
		"another sandbox": {good, "sandbox-b2", "b1"},
		"a device":        {good, "device-b1", "b1"},
		"no sandbox":      {good, "sandbox-", ""},
	} {
		if err := svc.AcceptSandboxNodeToken(t.Context(), "default", tc.node, tc.box, 1, time.Hour, tc.token); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if err := svc.AcceptSandboxNodeToken(t.Context(), "default", "sandbox-b1", "b1", 1, time.Hour, good); err != nil {
		t.Fatal(err)
	}
	connect := func(process string) error {
		r := httptest.NewRequest(http.MethodGet, "/ws/nodes", nil)
		r.Header.Set("Authorization", "Bearer "+good)
		_, err := svc.NodeAuthenticator()(r, node.RegisterPayload{NodeID: "sandbox-b1", Kind: "sandbox", DaemonInstance: process})
		return err
	}
	if err := connect("agent"); err != nil {
		t.Errorf("its agent: %v", err)
	}
	if err := connect("other"); !errors.Is(err, auth.ErrOtherProcess) {
		t.Errorf("another process: %v", err)
	}
	for _, row := range store.nodes {
		if row.ExpiresAt == nil || row.BindUntil == nil || strings.Contains(fmt.Sprint(row), good) {
			t.Error("the stored token has no end, or is stored as it is")
		}
	}
}
