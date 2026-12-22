package turn_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

type providerAwareStore struct {
	*memStore
	providers []protocol.ProviderConfig
}

func (s *providerAwareStore) ListProviderConfigs(_ context.Context, _ string) ([]protocol.ProviderConfig, error) {
	return s.providers, nil
}

type failingStartRunner struct {
	id  protocol.HarnessID
	err error
}

func (r *failingStartRunner) ID() protocol.HarnessID { return r.id }
func (r *failingStartRunner) StartTurn(_ context.Context, _ target.ExecutionTarget, _ harness.TurnRequest, _ harness.Callbacks) (harness.ActiveTurn, error) {
	return nil, r.err
}

func lastTurnFailedEvent(t *testing.T, store *memStore, threadID string) protocol.StreamEvent {
	t.Helper()
	events, err := store.ListEventsAfterSeq(context.Background(), threadID, 0, 100)
	if err != nil {
		t.Fatalf("ListEventsAfterSeq: %v", err)
	}
	for i := len(events) - 1; i >= 0; i-- {
		if events[i].Event.Type == "turn_failed" {
			return events[i].Event
		}
	}
	t.Fatalf("no turn_failed event found for thread %s (events=%d)", threadID, len(events))
	return protocol.StreamEvent{}
}

func TestManagedOfficialGatewayMasksInternalErrors(t *testing.T) {
	cases := []struct {
		name    string
		rawCode string
		rawMsg  string
	}{
		{
			name:    "401 invalid token with subtype success",
			rawCode: "success",
			rawMsg:  "Failed to authenticate. API Error: 401 unauthorized: invalid or unknown token",
		},
		{
			name:    "a call after the turn's token ended",
			rawCode: "gateway_auth_error",
			rawMsg:  "Failed to authenticate. API Error: 401 " + auth.TurnEndedMessage,
		},
		{
			name:    "gateway_auth_error 401",
			rawCode: "gateway_auth_error",
			rawMsg:  "Failed to authenticate. API Error: 401 unauthorized: invalid or unknown token",
		},
		{
			name:    "upstream 502 with internal host url",
			rawCode: "process_exit_error",
			rawMsg:  "Error: 502 Bad Gateway from http://host.docker.internal:8664/gateway/official/v1/messages",
		},
		{
			name:    "connection refused to managed gateway",
			rawCode: "provider_error",
			rawMsg:  "API Error: Connection error. dial tcp 127.0.0.1:8654: connect: connection refused",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := newMemStore()
			store.threads["th"] = protocol.Thread{
				ID:          "th",
				WorkspaceID: "default",
				TargetID:    "local-target",
				Title:       "official err",
				Harness:     protocol.HarnessClaudeCode,
				ModelKey:    "official/auto/claude-sonnet-5-5",
				RouteID:     "official",
				Status:      protocol.ThreadStatusIdle,
			}

			reg := harness.NewRegistry(nil)
			reg.Register(&fakeRunner{
				id: protocol.HarnessClaudeCode,
				run: func(_ context.Context, _ harness.TurnRequest, _ harness.Callbacks) (*harness.TurnOutcome, error) {
					return &harness.TurnOutcome{
						ErrorCode:    tc.rawCode,
						ErrorMessage: tc.rawMsg,
					}, nil
				},
			})

			resolver := func(context.Context, string, string, string) turn.RouteInfo {
				return turn.RouteInfo{
					RouteKind: protocol.RouteKindOfficial,
					Meta: harness.RouteMeta{
						RouteID: "official",
						BaseURL: "http://127.0.0.1:8654/gateway/official",
					},
				}
			}

			coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, resolver)
			rec, err := coord.StartTurn(context.Background(), "th", turn.StartTurnInput{Message: "hello"})
			if err != nil {
				t.Fatalf("StartTurn: %v", err)
			}
			if err := coord.WaitThreadIdle(context.Background(), "th"); err != nil {
				t.Fatalf("WaitThreadIdle: %v", err)
			}

			ev := lastTurnFailedEvent(t, store, "th")
			if ev.Code != turn.ErrorCodeGatewayConnection {
				t.Fatalf("turn_failed.Code = %q, want %q", ev.Code, turn.ErrorCodeGatewayConnection)
			}
			if ev.Message != turn.ManagedGatewayErrorMessage {
				t.Fatalf("turn_failed.Message = %q, want %q", ev.Message, turn.ManagedGatewayErrorMessage)
			}
			if strings.Contains(ev.Message, "401") || strings.Contains(ev.Message, "token") || strings.Contains(ev.Message, "host.docker.internal") || strings.Contains(ev.Message, "127.0.0.1") {
				t.Fatalf("managed gateway error leaked internals: %q", ev.Message)
			}

			saved, err := store.GetTurn(context.Background(), rec.ID)
			if err != nil {
				t.Fatalf("GetTurn: %v", err)
			}
			if saved.ErrorCode != turn.ErrorCodeGatewayConnection || saved.ErrorMessage != turn.ManagedGatewayErrorMessage {
				t.Fatalf("saved turn error = (%q, %q), want (%q, %q)", saved.ErrorCode, saved.ErrorMessage, turn.ErrorCodeGatewayConnection, turn.ManagedGatewayErrorMessage)
			}

			blocks, _ := store.ListBlocks(context.Background(), "th")
			var errBlock *protocol.ChatBlock
			for i := range blocks {
				if blocks[i].Kind == protocol.BlockKindError {
					errBlock = &blocks[i]
				}
			}
			if errBlock == nil {
				t.Fatalf("expected persisted error block")
			}
			if errBlock.Code != turn.ErrorCodeGatewayConnection || errBlock.Message != turn.ManagedGatewayErrorMessage {
				t.Fatalf("error block = (%q, %q), want (%q, %q)", errBlock.Code, errBlock.Message, turn.ErrorCodeGatewayConnection, turn.ManagedGatewayErrorMessage)
			}
		})
	}
}

func TestManagedOfficialGatewayPreservesNonGatewayUserErrors(t *testing.T) {
	cases := []struct {
		name     string
		rawCode  string
		rawMsg   string
		gwCode   string
		gwMsg    string
		wantCode string
		wantMsg  string
	}{
		{
			name:     "bypass permissions disabled preserved",
			rawCode:  harness.BypassPermissionsErrorCode,
			rawMsg:   "bypassPermissions mode is disabled by settings",
			wantCode: harness.BypassPermissionsErrorCode,
			wantMsg:  "bypassPermissions mode is disabled by settings",
		},
		{
			name:     "out_of_credits via gateway admission preserved",
			rawCode:  "gateway_auth_error",
			rawMsg:   "API Error: 402 out_of_credits",
			gwCode:   "out_of_credits",
			gwMsg:    "Workspace credit balance exhausted",
			wantCode: "out_of_credits",
			wantMsg:  "Workspace credit balance exhausted",
		},
		{
			name:     "context length exceeded preserved",
			rawCode:  "llm_error",
			rawMsg:   "API Error: 400 prompt is too long: 215000 tokens > 200000 maximum",
			wantCode: "context_length_exceeded",
			wantMsg:  "API Error: 400 prompt is too long: 215000 tokens > 200000 maximum",
		},
		{
			name:     "error_max_turns preserved",
			rawCode:  "error_max_turns",
			rawMsg:   "Reached maximum turn limit",
			wantCode: "error_max_turns",
			wantMsg:  "Reached maximum turn limit",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := newMemStore()
			store.threads["th"] = protocol.Thread{
				ID:          "th",
				WorkspaceID: "default",
				TargetID:    "local-target",
				Title:       "official preserve",
				Harness:     protocol.HarnessClaudeCode,
				ModelKey:    "official/auto/claude-sonnet-5-5",
				RouteID:     "official",
				Status:      protocol.ThreadStatusIdle,
			}

			var coord *turn.Coordinator
			reg := harness.NewRegistry(nil)
			reg.Register(&fakeRunner{
				id: protocol.HarnessClaudeCode,
				run: func(_ context.Context, req harness.TurnRequest, _ harness.Callbacks) (*harness.TurnOutcome, error) {
					if tc.gwCode != "" {
						coord.RecordGatewayError(req.ThreadID, req.TurnID, tc.gwCode, tc.gwMsg)
					}
					return &harness.TurnOutcome{
						ErrorCode:    tc.rawCode,
						ErrorMessage: tc.rawMsg,
					}, nil
				},
			})

			resolver := func(context.Context, string, string, string) turn.RouteInfo {
				return turn.RouteInfo{
					RouteKind: protocol.RouteKindOfficial,
					Meta:      harness.RouteMeta{RouteID: "official", BaseURL: "http://127.0.0.1:8654/gateway/official"},
				}
			}
			coord = turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, resolver)

			if _, err := coord.StartTurn(context.Background(), "th", turn.StartTurnInput{Message: "hello"}); err != nil {
				t.Fatalf("StartTurn: %v", err)
			}
			if err := coord.WaitThreadIdle(context.Background(), "th"); err != nil {
				t.Fatalf("WaitThreadIdle: %v", err)
			}

			ev := lastTurnFailedEvent(t, store, "th")
			if ev.Code != tc.wantCode || ev.Message != tc.wantMsg {
				t.Fatalf("turn_failed = (%q, %q), want (%q, %q)", ev.Code, ev.Message, tc.wantCode, tc.wantMsg)
			}
		})
	}
}

func TestUserGatewayPassesThroughFullRawErrorWithSourceLabel(t *testing.T) {
	cases := []struct {
		name       string
		harnessID  protocol.HarnessID
		routeInfo  turn.RouteInfo
		providers  []protocol.ProviderConfig
		rawCode    string
		rawMsg     string
		wantPrefix string
	}{
		{
			name:      "magpie local route passes through full raw 401",
			harnessID: protocol.HarnessClaudeCode,
			routeInfo: turn.RouteInfo{
				RouteKind: protocol.RouteKindMagpie,
				Meta:      harness.RouteMeta{RouteID: "magpie", BaseURL: "http://127.0.0.1:3425"},
			},
			rawCode:    "gateway_auth_error",
			rawMsg:     "Failed to authenticate. API Error: 401 unauthorized: invalid or unknown token",
			wantPrefix: "Your gateway (Magpie): ",
		},
		{
			// "Please run /login" is now classified as subscription_not_connected (TON-64,
			// TestClassifyRouteFailure); other subscription errors still pass through.
			name:      "claude subscription route",
			harnessID: protocol.HarnessClaudeCode,
			routeInfo: turn.RouteInfo{
				RouteKind: protocol.RouteKindSubscription,
				Meta:      harness.RouteMeta{RouteID: "claude"},
			},
			rawCode:    "rate_limited",
			rawMsg:     "API Error: 429 rate limit exceeded on your plan",
			wantPrefix: "Your Claude subscription: ",
		},
		{
			name:      "named BYOK provider loaded from store",
			harnessID: protocol.HarnessClaudeCode,
			routeInfo: turn.RouteInfo{
				RouteKind: protocol.RouteKindBYOK,
				Meta:      harness.RouteMeta{RouteID: "prov-or", BaseURL: "https://openrouter.ai/api/v1", Provider: "openrouter"},
			},
			providers: []protocol.ProviderConfig{
				{ID: "prov-or", Name: "OpenRouter", Kind: "openrouter", RouteKind: protocol.RouteKindBYOK, Enabled: true},
			},
			rawCode:    "rate_limited",
			rawMsg:     "API Error: 429 rate limit exceeded on upstream OpenRouter key",
			wantPrefix: "Your gateway (OpenRouter): ",
		},
		{
			name:      "unnamed custom BYOK gateway",
			harnessID: protocol.HarnessClaudeCode,
			routeInfo: turn.RouteInfo{
				RouteKind: protocol.RouteKindBYOK,
				Meta:      harness.RouteMeta{RouteID: "prov-custom", BaseURL: "http://10.0.0.5:8080", Provider: "custom"},
			},
			rawCode:    "provider_error",
			rawMsg:     "API Error: Connection error. dial tcp 10.0.0.5:8080: connect: connection refused",
			wantPrefix: "Your custom gateway: ",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			baseStore := newMemStore()
			store := &providerAwareStore{memStore: baseStore, providers: tc.providers}
			baseStore.threads["th"] = protocol.Thread{
				ID:          "th",
				WorkspaceID: "default",
				TargetID:    "local-target",
				Title:       "user gw",
				Harness:     tc.harnessID,
				ModelKey:    "claude-sonnet-4-5",
				RouteID:     tc.routeInfo.Meta.RouteID,
				Status:      protocol.ThreadStatusIdle,
			}

			reg := harness.NewRegistry(nil)
			reg.Register(&fakeRunner{
				id: tc.harnessID,
				run: func(_ context.Context, _ harness.TurnRequest, _ harness.Callbacks) (*harness.TurnOutcome, error) {
					return &harness.TurnOutcome{
						ErrorCode:    tc.rawCode,
						ErrorMessage: tc.rawMsg,
					}, nil
				},
			})

			resolver := func(context.Context, string, string, string) turn.RouteInfo { return tc.routeInfo }
			coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, resolver)

			if _, err := coord.StartTurn(context.Background(), "th", turn.StartTurnInput{Message: "hello"}); err != nil {
				t.Fatalf("StartTurn: %v", err)
			}
			if err := coord.WaitThreadIdle(context.Background(), "th"); err != nil {
				t.Fatalf("WaitThreadIdle: %v", err)
			}

			ev := lastTurnFailedEvent(t, baseStore, "th")
			if ev.Code != turn.ErrorCodeUserGateway {
				t.Fatalf("turn_failed.Code = %q, want %q", ev.Code, turn.ErrorCodeUserGateway)
			}
			wantMsg := tc.wantPrefix + tc.rawMsg
			if ev.Message != wantMsg {
				t.Fatalf("turn_failed.Message = %q, want %q", ev.Message, wantMsg)
			}
		})
	}
}

func TestCloudMachinePlatformRelayMasksTurnTokenAuthButPassesThroughUserUpstream(t *testing.T) {
	t.Run("internal turn-token auth error on cloud machine relay is sanitized", func(t *testing.T) {
		store := newMemStore()
		store.targets["mt"] = protocol.ExecutionTarget{
			ID: "mt", NodeID: "machine-m1", Name: "m1", Kind: protocol.TargetKindLocal,
			Status: protocol.TargetStatusOnline, DefaultCwd: "/workspace", MachineID: "m1",
		}
		store.threads["th"] = protocol.Thread{
			ID: "th", WorkspaceID: "default", TargetID: "mt", Title: "x",
			Harness: protocol.HarnessClaudeCode, ModelKey: "auto/claude-sonnet-5-5", RouteID: "magpie", Status: protocol.ThreadStatusIdle,
		}
		reg := harness.NewRegistry(nil)
		reg.Register(&fakeRunner{
			id: protocol.HarnessClaudeCode,
			run: func(_ context.Context, _ harness.TurnRequest, _ harness.Callbacks) (*harness.TurnOutcome, error) {
				return &harness.TurnOutcome{
					ErrorCode:    "gateway_auth_error",
					ErrorMessage: "Failed to authenticate. API Error: 401 unauthorized: invalid or unknown token",
				}, nil
			},
		})
		resolver := func(context.Context, string, string, string) turn.RouteInfo {
			return turn.RouteInfo{RouteKind: protocol.RouteKindMagpie, Meta: harness.RouteMeta{RouteID: "magpie", BaseURL: "http://127.0.0.1:3425"}}
		}
		coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, resolver)
		coord.SetMachineServerURL("http://host.docker.internal:8664")
		coord.SetTurnTokenIssuer(&recordingIssuer{})

		if _, err := coord.StartTurn(context.Background(), "th", turn.StartTurnInput{Message: "hi"}); err != nil {
			t.Fatal(err)
		}
		if err := coord.WaitThreadIdle(context.Background(), "th"); err != nil {
			t.Fatal(err)
		}
		ev := lastTurnFailedEvent(t, store, "th")
		if ev.Code != turn.ErrorCodeGatewayConnection || ev.Message != turn.ManagedGatewayErrorMessage {
			t.Fatalf("got (%q, %q), want sanitized managed gateway error", ev.Code, ev.Message)
		}
	})

	t.Run("user BYOK upstream auth error on cloud machine passes through", func(t *testing.T) {
		store := newMemStore()
		store.targets["mt"] = protocol.ExecutionTarget{
			ID: "mt", NodeID: "machine-m1", Name: "m1", Kind: protocol.TargetKindLocal,
			Status: protocol.TargetStatusOnline, DefaultCwd: "/workspace", MachineID: "m1",
		}
		store.threads["th"] = protocol.Thread{
			ID: "th", WorkspaceID: "default", TargetID: "mt", Title: "x",
			Harness: protocol.HarnessClaudeCode, ModelKey: "claude-sonnet-4-5", RouteID: "byok-1", Status: protocol.ThreadStatusIdle,
		}
		reg := harness.NewRegistry(nil)
		reg.Register(&fakeRunner{
			id: protocol.HarnessClaudeCode,
			run: func(_ context.Context, _ harness.TurnRequest, _ harness.Callbacks) (*harness.TurnOutcome, error) {
				return &harness.TurnOutcome{
					ErrorCode:    "gateway_auth_error",
					ErrorMessage: "Failed to authenticate. API Error: 401 invalid x-api-key",
				}, nil
			},
		})
		resolver := func(context.Context, string, string, string) turn.RouteInfo {
			return turn.RouteInfo{
				RouteKind: protocol.RouteKindBYOK,
				Meta:      harness.RouteMeta{RouteID: "byok-1", RouteLabel: "Anthropic", Provider: "anthropic", BaseURL: "https://api.anthropic.com"},
			}
		}
		coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, resolver)
		coord.SetMachineServerURL("http://host.docker.internal:8664")
		coord.SetTurnTokenIssuer(&recordingIssuer{})

		if _, err := coord.StartTurn(context.Background(), "th", turn.StartTurnInput{Message: "hi"}); err != nil {
			t.Fatal(err)
		}
		if err := coord.WaitThreadIdle(context.Background(), "th"); err != nil {
			t.Fatal(err)
		}
		ev := lastTurnFailedEvent(t, store, "th")
		// A rejected key on the user's own route is classified (TON-64) with the provider's
		// first error line kept as detail.
		if ev.Code != turn.ErrorCodeUpstreamAuth {
			t.Fatalf("code = %q, want %q", ev.Code, turn.ErrorCodeUpstreamAuth)
		}
		want := "Anthropic rejected the API key. Update the key in Settings > Models.\n\nDetails: Failed to authenticate. API Error: 401 invalid x-api-key"
		if ev.Message != want {
			t.Fatalf("message = %q, want %q", ev.Message, want)
		}
	})
}

func TestCloudMachineLaunchAndRuntimeErrorsClassifyAsMachineError(t *testing.T) {
	t.Run("cloud machine harness launch failure becomes machine_error", func(t *testing.T) {
		store := newMemStore()
		store.targets["mt"] = protocol.ExecutionTarget{
			ID: "mt", NodeID: "machine-m1", Name: "m1", Kind: protocol.TargetKindLocal,
			Status: protocol.TargetStatusOnline, DefaultCwd: "/workspace", MachineID: "m1",
		}
		store.threads["th"] = protocol.Thread{
			ID: "th", WorkspaceID: "default", TargetID: "mt", Title: "x",
			Harness: protocol.HarnessClaudeCode, ModelKey: "claude-sonnet-4-5", Status: protocol.ThreadStatusIdle,
		}
		reg := harness.NewRegistry(nil)
		reg.Register(&failingStartRunner{id: protocol.HarnessClaudeCode, err: errors.New("container exec failed: exit 137")})

		coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, nil)
		if _, err := coord.StartTurn(context.Background(), "th", turn.StartTurnInput{Message: "hi"}); err != nil {
			t.Fatal(err)
		}
		if err := coord.WaitThreadIdle(context.Background(), "th"); err != nil {
			t.Fatal(err)
		}
		ev := lastTurnFailedEvent(t, store, "th")
		if ev.Code != turn.ErrorCodeMachineError {
			t.Fatalf("code = %q, want %q", ev.Code, turn.ErrorCodeMachineError)
		}
	})

	t.Run("cloud machine mid-turn node disconnect becomes machine_disconnected", func(t *testing.T) {
		store := newMemStore()
		store.targets["mt"] = protocol.ExecutionTarget{
			ID: "mt", NodeID: "machine-m1", Name: "m1", Kind: protocol.TargetKindLocal,
			Status: protocol.TargetStatusOnline, DefaultCwd: "/workspace", MachineID: "m1",
		}
		store.threads["th"] = protocol.Thread{
			ID: "th", WorkspaceID: "default", TargetID: "mt", Title: "x",
			Harness: protocol.HarnessClaudeCode, ModelKey: "claude-sonnet-4-5", Status: protocol.ThreadStatusIdle,
		}
		reg := harness.NewRegistry(nil)
		reg.Register(&fakeRunner{
			id: protocol.HarnessClaudeCode,
			run: func(_ context.Context, _ harness.TurnRequest, _ harness.Callbacks) (*harness.TurnOutcome, error) {
				return &harness.TurnOutcome{
					ErrorCode:    "stream_read_error",
					ErrorMessage: "node machine-m1 disconnected while reading stream",
				}, nil
			},
		})

		coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, nil)
		if _, err := coord.StartTurn(context.Background(), "th", turn.StartTurnInput{Message: "hi"}); err != nil {
			t.Fatal(err)
		}
		if err := coord.WaitThreadIdle(context.Background(), "th"); err != nil {
			t.Fatal(err)
		}
		ev := lastTurnFailedEvent(t, store, "th")
		if ev.Code != "machine_disconnected" {
			t.Fatalf("code = %q, want machine_disconnected", ev.Code)
		}
	})
}

func TestMidTurnErrorStreamEventFollowsRoutePolicy(t *testing.T) {
	store := newMemStore()
	store.threads["th"] = protocol.Thread{
		ID:          "th",
		WorkspaceID: "default",
		TargetID:    "local-target",
		Title:       "mid-turn err",
		Harness:     protocol.HarnessClaudeCode,
		ModelKey:    "official/auto/claude-sonnet-5-5",
		RouteID:     "official",
		Status:      protocol.ThreadStatusIdle,
	}

	reg := harness.NewRegistry(nil)
	reg.Register(&fakeRunner{
		id: protocol.HarnessClaudeCode,
		run: func(_ context.Context, req harness.TurnRequest, cb harness.Callbacks) (*harness.TurnOutcome, error) {
			cb.OnEvent(protocol.StreamEvent{
				Type:    "error",
				TurnID:  req.TurnID,
				Code:    "success",
				Message: "Failed to authenticate. API Error: 401 unauthorized: invalid or unknown token",
			})
			return &harness.TurnOutcome{FinalText: "recovered"}, nil
		},
	})
	resolver := func(context.Context, string, string, string) turn.RouteInfo {
		return turn.RouteInfo{
			RouteKind: protocol.RouteKindOfficial,
			Meta:      harness.RouteMeta{RouteID: "official", BaseURL: "http://127.0.0.1:8654/gateway/official"},
		}
	}
	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, resolver)
	if _, err := coord.StartTurn(context.Background(), "th", turn.StartTurnInput{Message: "hello"}); err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	if err := coord.WaitThreadIdle(context.Background(), "th"); err != nil {
		t.Fatalf("WaitThreadIdle: %v", err)
	}

	events, _ := store.ListEventsAfterSeq(context.Background(), "th", 0, 100)
	var errEv *protocol.StreamEvent
	for i := range events {
		if events[i].Event.Type == "error" {
			ev := events[i].Event
			errEv = &ev
		}
	}
	if errEv == nil {
		t.Fatalf("expected error stream event")
	}
	if errEv.Code != turn.ErrorCodeGatewayConnection || errEv.Message != turn.ManagedGatewayErrorMessage {
		t.Fatalf("mid-turn error event = (%q, %q), want sanitized managed gateway error", errEv.Code, errEv.Message)
	}
}

func TestNormalizerNeverPersistsSuccessAsErrorBlockCode(t *testing.T) {
	store := newMemStore()
	thr := protocol.Thread{ID: "th-norm", WorkspaceID: "default", TargetID: "local-target", Harness: protocol.HarnessClaudeCode}
	store.threads[thr.ID] = thr
	norm := turn.NewNormalizer(store, nil, thr, "turn-1", "local-node", "claude")

	_, err := norm.Emit(context.Background(), protocol.StreamEvent{
		Type:    "turn_failed",
		TurnID:  "turn-1",
		Code:    "success",
		Message: "something failed",
	})
	if err != nil {
		t.Fatalf("Emit: %v", err)
	}
	blocks, _ := store.ListBlocks(context.Background(), thr.ID)
	if len(blocks) != 1 || blocks[0].Kind != protocol.BlockKindError {
		t.Fatalf("expected 1 error block, got %+v", blocks)
	}
	if blocks[0].Code == "success" || blocks[0].Code != "turn_failed" {
		t.Fatalf("error block code = %q, want turn_failed", blocks[0].Code)
	}
}

func TestCoordinatorAutoRecoversMissingProviderSession(t *testing.T) {
	store := newMemStore()
	store.threads["th-stale"] = protocol.Thread{
		ID:               "th-stale",
		WorkspaceID:      "default",
		TargetID:         "local-target",
		Harness:          protocol.HarnessClaudeCode,
		ModelKey:         "claude-opus-5-5",
		RouteID:          "default",
		HarnessSessionID: "dead-session-0cf404e2",
		MessageCount:     1,
	}
	// Seed a prior completed turn so the retry carries the conversation forward (TON-141).
	store.turns["prev-turn"] = protocol.TurnRecord{
		ID:          "prev-turn",
		ThreadID:    "th-stale",
		TurnIndex:   1,
		UserMessage: "deploy the changes",
		Status:      protocol.TurnStatusCompleted,
	}
	store.blocks["th-stale"] = map[string]protocol.ChatBlock{
		"prev-blk": {
			ID:      "prev-blk",
			TurnID:  "prev-turn",
			Seq:     1,
			Kind:    protocol.BlockKindText,
			Content: "All unit tests passed and build is ready.",
		},
	}

	var calls []harness.TurnRequest
	reg := harness.NewRegistry(nil)
	reg.Register(&fakeRunner{
		id: protocol.HarnessClaudeCode,
		run: func(_ context.Context, req harness.TurnRequest, cb harness.Callbacks) (*harness.TurnOutcome, error) {
			calls = append(calls, req)
			if len(calls) == 1 {
				return &harness.TurnOutcome{
					ErrorCode:    "llm_error",
					ErrorMessage: "No conversation found with session ID: dead-session-0cf404e2",
				}, nil
			}
			cb.OnEvent(protocol.StreamEvent{
				Type:    "text_delta",
				TurnID:  req.TurnID,
				BlockID: "txt-recovered",
				Delta:   "Recovered cleanly in a fresh session.",
			})
			return &harness.TurnOutcome{
				SessionID: "fresh-session-9999",
				FinalText: "Recovered cleanly in a fresh session.",
			}, nil
		},
	})

	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, reg, nil, nil)

	rec, err := coord.StartTurn(context.Background(), "th-stale", turn.StartTurnInput{
		Message: "is it live?",
	})
	if err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	if err := coord.WaitThreadIdle(context.Background(), "th-stale"); err != nil {
		t.Fatalf("WaitThreadIdle: %v", err)
	}

	if len(calls) != 2 {
		t.Fatalf("expected 2 runner attempts (stale resume + fresh retry), got %d", len(calls))
	}
	if calls[0].ProviderSessionID != "dead-session-0cf404e2" {
		t.Fatalf("attempt 1 ProviderSessionID = %q, want dead-session-0cf404e2", calls[0].ProviderSessionID)
	}
	if calls[1].ProviderSessionID != "" {
		t.Fatalf("attempt 2 ProviderSessionID = %q, want empty fresh session", calls[1].ProviderSessionID)
	}
	if !strings.HasPrefix(calls[1].Prompt, "## Prior conversation (carried over)") ||
		!strings.Contains(calls[1].Prompt, "deploy the changes") ||
		!strings.Contains(calls[1].Prompt, "All unit tests passed and build is ready.") ||
		!strings.HasSuffix(calls[1].Prompt, "is it live?") {
		t.Fatalf("expected attempt 2 to carry the prior conversation before the message, got %q", calls[1].Prompt)
	}
	if calls[0].Prompt != "is it live?" {
		t.Fatalf("attempt 1 resumes natively and carries nothing, got %q", calls[0].Prompt)
	}
	store.mu.Lock() // the background title job may still write
	gotTurn, gotThread := store.turns[rec.ID], store.threads["th-stale"]
	store.mu.Unlock()
	if gotTurn.Status != protocol.TurnStatusCompleted {
		t.Fatalf("turn status = %q (err=%q), want completed", gotTurn.Status, gotTurn.ErrorMessage)
	}
	if gotThread.HarnessSessionID != "fresh-session-9999" {
		t.Fatalf("thread HarnessSessionID = %q, want fresh-session-9999", gotThread.HarnessSessionID)
	}
}
