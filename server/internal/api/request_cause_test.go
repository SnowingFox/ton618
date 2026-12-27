package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Who is confirmed to have caused what a request starts (TON-499): a person's own request, that person. An agent's,
// whoever caused its turn. What an agent on a person's computer says about itself confirms nobody but that person.
func TestWhoCausedARequest(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()
	srv := NewServer(Dependencies{Config: config.Config{AuthMode: "local"}, DB: store})
	u, err := store.CreateUser(ctx, protocol.User{WorkspaceID: db.DefaultWorkspaceID, Name: "bob", Email: "bob-" + uuid.NewString()[:8] + "@t.test", Role: "member"})
	if err != nil {
		t.Fatal(err)
	}
	me, bob := db.DefaultUserID, u.ID
	th, err := store.CreateThread(ctx, protocol.Thread{WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, Title: "t", Harness: protocol.HarnessClaudeCode, CreatedByUserID: me})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), th.ID) })
	turnOf := func(by string) string {
		tr, err := store.CreateTurn(ctx, protocol.TurnRecord{ThreadID: th.ID, UserID: me, CausedBy: by, UserMessage: "x", Status: protocol.TurnStatusCompleted})
		if err != nil {
			t.Fatal(err)
		}
		return tr.ID
	}
	owner := auth.Principal{Kind: auth.PrincipalLocalOwner, WorkspaceID: db.DefaultWorkspaceID, UserID: me}
	token := func(by string) auth.Principal {
		return auth.Principal{Kind: auth.PrincipalTurn, WorkspaceID: db.DefaultWorkspaceID, UserID: me, ThreadID: th.ID, CausedBy: by}
	}
	for name, tc := range map[string]struct {
		p            auth.Principal
		thread, turn string
		want         string
	}{
		"a person": {owner, "", "", me},
		"an agent, its turn caused by its person":      {token(me), "", "", me},
		"an agent, its turn caused by another person":  {token(bob), "", "", bob},
		"an agent, nobody known":                       {token(""), "", "", ""},
		"an agent's CLI, its turn caused by me":        {owner, th.ID, turnOf(me), me},
		"an agent's CLI, its turn caused by somebody":  {owner, th.ID, turnOf(bob), ""},
		"an agent's CLI, nobody known":                 {owner, th.ID, turnOf(""), ""},
		"an agent's CLI that names no turn":            {owner, th.ID, "", ""},
		"an agent's CLI that names a thread not there": {owner, "nope", turnOf(me), ""},
		"a node": {auth.Principal{Kind: auth.PrincipalNode, UserID: me}, "", "", ""},
	} {
		r := httptest.NewRequest(http.MethodPost, "/", nil).WithContext(auth.WithPrincipal(ctx, tc.p))
		if tc.thread != "" {
			r.Header.Set(ActingThreadHeader, tc.thread)
		}
		if tc.turn != "" {
			r.Header.Set(ActingTurnHeader, tc.turn)
		}
		if got := srv.causedBy(r); got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
	// A timer keeps who caused the turn that set it.
	w, err := store.CreateWakeup(ctx, db.WakeupRow{WorkspaceID: db.DefaultWorkspaceID, CausedBy: bob, ThreadWakeup: protocol.ThreadWakeup{ThreadID: th.ID, Message: "later", CreatedByUserID: me}}, time.Now().Add(time.Hour))
	if err != nil || w.CausedBy != bob || w.CreatedByUserID != me {
		t.Fatalf("timer = %+v, %v", w, err)
	}
}

// How the person was signed in (TON-528). An agent on their computer uses their sign-in and names its turn: that is never
// their own message, and no better than their sign-in or that turn.
func TestHowTheCauseOfARequestWasSignedIn(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()
	srv := NewServer(Dependencies{Config: config.Config{AuthMode: "local"}, DB: store})
	me := db.DefaultUserID
	th, err := store.CreateThread(ctx, protocol.Thread{WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, Title: "t", Harness: protocol.HarnessClaudeCode, CreatedByUserID: me})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), th.ID) })
	turnVia := func(via protocol.SignIn) string {
		tr, err := store.CreateTurn(ctx, protocol.TurnRecord{ThreadID: th.ID, UserID: me, CausedBy: me, CausedVia: via, CausedDirectly: true, UserMessage: "x", Status: protocol.TurnStatusCompleted})
		if err != nil {
			t.Fatal(err)
		}
		return tr.ID
	}
	signedIn := func(kind string) auth.Principal {
		return auth.Principal{Kind: auth.PrincipalUser, WorkspaceID: db.DefaultWorkspaceID, UserID: me, SessionID: "s", ClientKind: kind}
	}
	token := auth.Principal{Kind: auth.PrincipalTurn, WorkspaceID: db.DefaultWorkspaceID, UserID: me, ThreadID: th.ID, CausedBy: me, CausedVia: protocol.SignInWeb, CausedDirectly: true}
	mine := func(via protocol.SignIn, directly bool) protocol.Cause {
		return protocol.Cause{By: me, Via: via, Directly: directly}
	}
	for name, tc := range map[string]struct {
		p    auth.Principal
		turn string // the caller says that it is an agent in this turn
		want protocol.Cause
	}{
		"a browser":                         {signedIn("web"), "", mine(protocol.SignInWeb, true)},
		"a CLI":                             {signedIn("cli"), "", mine(protocol.SignInCLI, true)},
		"the local owner":                   {auth.Principal{Kind: auth.PrincipalLocalOwner, WorkspaceID: db.DefaultWorkspaceID, UserID: me}, "", mine("", true)},
		"a turn token":                      {token, "", mine(protocol.SignInWeb, false)},
		"an agent's CLI, a turn from there": {signedIn("cli"), turnVia(protocol.SignInWeb), mine(protocol.SignInCLI, false)},
		"an agent's CLI, a turn by a key":   {signedIn("cli"), turnVia(protocol.SignInAPIKey), mine(protocol.SignInAPIKey, false)},
		"an agent with a browser's sign-in": {signedIn("web"), turnVia(protocol.SignInWeb), mine(protocol.SignInWeb, false)},
	} {
		r := httptest.NewRequest(http.MethodPost, "/", nil).WithContext(auth.WithPrincipal(ctx, tc.p))
		if tc.turn != "" {
			r.Header.Set(ActingThreadHeader, th.ID)
			r.Header.Set(ActingTurnHeader, tc.turn)
		}
		if got := srv.cause(r); got != tc.want {
			t.Errorf("%s: %+v, want %+v", name, got, tc.want)
		}
	}
}
