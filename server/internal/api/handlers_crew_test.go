package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/kv"
	"github.com/SnowingFox/ton618/server/internal/machines/lifecycle"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// TestBotCrewDefaultsIssueCaptainAndLimit covers POST /api/threads for a bot's crew: defaults
// come from the request, then the bot's crew config, then the bot thread itself (its target,
// harness, model with its route, effort and project), then the project; `--issue` makes the
// issue the bot's; and an agent cannot exceed BotConfig.MaxConcurrentCrew (the owner can).
func TestBotCrewDefaultsIssueCaptainAndLimit(t *testing.T) {
	svc := auth.NewService(newMemAuthStore(), kv.NewMemory(), config.Config{AuthMode: "local"}, auth.Options{})
	srv, _ := newMachinesAPITestServerWithAuth(t, svc)
	h := srv.Router()
	ctx := context.Background()
	suffix := uuid.NewString()[:6]

	mkMachine := func(name string) lifecycle.MachineDetail {
		t.Helper()
		rec := machinesDoJSON(t, h, http.MethodPost, "/api/machines", map[string]any{"name": name, "size": "small", "start": false})
		if rec.Code != http.StatusCreated {
			t.Fatalf("create machine: %d %s", rec.Code, rec.Body)
		}
		var m lifecycle.MachineDetail
		_ = json.Unmarshal(rec.Body.Bytes(), &m)
		t.Cleanup(func() { _ = srv.machines.Delete(context.Background(), m.ID) })
		return m
	}
	mkProject := func(name string) protocol.Project {
		t.Helper()
		p, err := srv.db.CreateProject(ctx, protocol.Project{
			WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, Name: name + " " + suffix,
			Cwd: "/tmp/crew-" + name + "-" + suffix, RepoURL: "https://github.com/acme/" + name + ".git", DefaultHarness: protocol.HarnessOpenCode,
			DefaultModelKey: "project-model", DefaultRouteID: "project-route",
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = srv.db.DeleteProject(context.Background(), p.ID) })
		return p
	}
	botMachine, crewMachine := mkMachine("crew-bot-home"), mkMachine("crew-config")
	skills, other := mkProject("skills"), mkProject("other")

	// Like the "Skills" bot: runs on a cloud machine with a magpie model, no crew config.
	mkBot := func(name string, cfg *protocol.BotConfig) protocol.Thread {
		t.Helper()
		b, err := srv.db.CreateThread(ctx, protocol.Thread{
			WorkspaceID: db.DefaultWorkspaceID, ProjectID: skills.ID, TargetID: botMachine.TargetID, Title: name,
			Harness: protocol.HarnessClaudeCode, ModelKey: "team-relay/deepseek-v4.1-flash", RouteID: "magpie",
			Effort: protocol.EffortLow, Status: protocol.ThreadStatusIdle, IsCaptain: true, BotConfig: cfg,
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = srv.db.DeleteThread(context.Background(), b.ID) })
		return b
	}
	call := func(tok, acting, method, path string, body any) *httptest.ResponseRecorder {
		t.Helper()
		var buf bytes.Buffer
		_ = json.NewEncoder(&buf).Encode(body)
		req := httptest.NewRequest(method, path, &buf)
		req.Header.Set("Content-Type", "application/json")
		req.RemoteAddr = "127.0.0.1:50000"
		req.Host = "127.0.0.1:8618"
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
			req.Host = "host.docker.internal:8628"
		}
		if acting != "" {
			req.Header.Set(ActingThreadHeader, acting)
		} else if tok == "" {
			req.Header.Set("Origin", "http://127.0.0.1:8618") // a person in the browser
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	tokenFor := func(bot protocol.Thread) string {
		t.Helper()
		tok, err := svc.IssueTurnToken(ctx, db.DefaultWorkspaceID, bot.ID, "tu-"+bot.ID[:8], "", "", 0)
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}
	create := func(tok, acting string, body map[string]any) (protocol.Thread, *httptest.ResponseRecorder) {
		t.Helper()
		rec := call(tok, acting, http.MethodPost, "/api/threads", body)
		var th protocol.Thread
		if rec.Code == http.StatusCreated {
			_ = json.Unmarshal(rec.Body.Bytes(), &th)
			t.Cleanup(func() { _ = srv.db.DeleteThread(context.Background(), th.ID) })
		}
		return th, rec
	}

	plainBot := mkBot("Skills "+suffix, nil)
	emptyCfgBot := mkBot("Skills empty cfg "+suffix, &protocol.BotConfig{BranchPrefix: "skills"})
	cfgBot := mkBot("Configured "+suffix, &protocol.BotConfig{
		CrewMachineID: crewMachine.ID, CrewHarness: protocol.HarnessCodex,
		CrewModelKey: "crew-model", CrewRouteID: "crew-route", CrewEffort: protocol.EffortMedium,
	})
	harnessOnlyBot := mkBot("Harness only "+suffix, &protocol.BotConfig{CrewHarness: protocol.HarnessCodex})

	type want struct {
		target, project, model, route string
		harness                       protocol.HarnessID
		effort                        protocol.EffortLevel
	}
	sameAsBot := want{botMachine.TargetID, skills.ID, "team-relay/deepseek-v4.1-flash", "magpie", protocol.HarnessClaudeCode, protocol.EffortLow}
	cases := []struct {
		name string
		bot  protocol.Thread
		body map[string]any
		want want
	}{
		{"no crew config inherits the bot", plainBot, map[string]any{"title": "crew"}, sameAsBot},
		{"empty crew runtime/model inherits the bot", emptyCfgBot, map[string]any{"title": "crew"}, sameAsBot},
		{"another project keeps the bot's runtime and model", plainBot, map[string]any{"title": "crew", "projectId": other.ID},
			want{botMachine.TargetID, other.ID, "team-relay/deepseek-v4.1-flash", "magpie", protocol.HarnessClaudeCode, protocol.EffortLow}},
		{"explicit flags win", plainBot, map[string]any{"title": "crew", "harness": "codex", "modelKey": "gpt-x", "routeId": "openai", "effort": "max"},
			want{botMachine.TargetID, skills.ID, "gpt-x", "openai", protocol.HarnessCodex, protocol.EffortMax}},
		{"explicit model of the bot takes the bot's route", plainBot, map[string]any{"title": "crew", "modelKey": "team-relay/deepseek-v4.1-flash"}, sameAsBot},
		{"crew config wins over the bot", cfgBot, map[string]any{"title": "crew"},
			want{crewMachine.TargetID, skills.ID, "crew-model", "crew-route", protocol.HarnessCodex, protocol.EffortMedium}},
		{"bot's model never crosses to another crew harness", harnessOnlyBot, map[string]any{"title": "crew"},
			want{botMachine.TargetID, skills.ID, "project-model", "project-route", protocol.HarnessCodex, protocol.EffortLow}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			th, rec := create(tokenFor(tc.bot), "", tc.body)
			if rec.Code != http.StatusCreated {
				t.Fatalf("create crew: %d %s", rec.Code, rec.Body)
			}
			got := want{th.TargetID, th.ProjectID, th.ModelKey, th.RouteID, th.Harness, th.Effort}
			if got != tc.want || th.CaptainID != tc.bot.ID {
				t.Fatalf("crew = %+v captain %s, want %+v captain %s", got, th.CaptainID, tc.want, tc.bot.ID)
			}
			// The project checkout lives on the project's (local) target, not on the machine.
			if th.Cwd != "" {
				t.Fatalf("crew on a foreign target must not get the local project cwd, got %q", th.Cwd)
			}
		})
	}

	// The owner spawning crew for a bot from the panel gets the same defaults.
	if th, rec := create("", "", map[string]any{"title": "owner crew", "captainId": plainBot.ID}); rec.Code != http.StatusCreated ||
		th.TargetID != botMachine.TargetID || th.ModelKey != sameAsBot.model || th.RouteID != "magpie" || th.ProjectID != skills.ID {
		t.Fatalf("owner crew for bot: %d %+v", rec.Code, th)
	}

	t.Run("crew issue becomes the bot's", func(t *testing.T) {
		unowned, err := srv.db.CreateIssue(ctx, protocol.Issue{WorkspaceID: db.DefaultWorkspaceID, ProjectID: skills.ID, Title: "Unowned " + suffix})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = srv.db.DeleteIssue(context.Background(), db.DefaultWorkspaceID, unowned.ID) })
		owned, err := srv.db.CreateIssue(ctx, protocol.Issue{WorkspaceID: db.DefaultWorkspaceID, ProjectID: skills.ID, Title: "Owned " + suffix, CaptainID: cfgBot.ID})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = srv.db.DeleteIssue(context.Background(), db.DefaultWorkspaceID, owned.ID) })

		// Unowned issue adopts the spawning bot as its captain.
		th, rec := create(tokenFor(plainBot), "", map[string]any{"issueId": unowned.Code})
		if rec.Code != http.StatusCreated {
			t.Fatalf("crew --issue %s: %d %s", unowned.Code, rec.Code, rec.Body)
		}
		if got, err := srv.db.GetIssue(ctx, db.DefaultWorkspaceID, unowned.ID); err != nil || got.AssignedThreadID != th.ID || got.CaptainID != plainBot.ID || got.Status != protocol.IssueStatusInProgress {
			t.Fatalf("issue %s after crew link = %+v err=%v (want assignee %s captain %s in_progress)", unowned.Code, got, err, th.ID, plainBot.ID)
		}
		// Another captain's turn token cannot hijack cfgBot's issue (TON-261).
		if _, rec := create(tokenFor(plainBot), "", map[string]any{"issueId": owned.Code}); rec.Code != http.StatusForbidden {
			t.Fatalf("plainBot turn token hijacking cfgBot issue %s: got %d %s, want 403", owned.Code, rec.Code, rec.Body)
		}
		// The human owner (who writes both bots) keeps the issue's existing captain when linking crew.
		th, rec = create("", "", map[string]any{"captainId": plainBot.ID, "issueId": owned.Code})
		if rec.Code != http.StatusCreated {
			t.Fatalf("owner crew --issue %s: %d %s", owned.Code, rec.Code, rec.Body)
		}
		if got, err := srv.db.GetIssue(ctx, db.DefaultWorkspaceID, owned.ID); err != nil || got.AssignedThreadID != th.ID || got.CaptainID != cfgBot.ID || got.Status != protocol.IssueStatusInProgress {
			t.Fatalf("issue %s after owner crew link = %+v err=%v (want assignee %s captain %s in_progress)", owned.Code, got, err, th.ID, cfgBot.ID)
		}
	})

	t.Run("default cap when unset", func(t *testing.T) {
		if turn.DefaultMaxConcurrentCrew != 10 {
			t.Fatalf("DefaultMaxConcurrentCrew = %d, want 10", turn.DefaultMaxConcurrentCrew)
		}
		if got := botMaxConcurrentCrew(protocol.Thread{}); got != turn.DefaultMaxConcurrentCrew {
			t.Fatalf("unset cap = %d, want %d", got, turn.DefaultMaxConcurrentCrew)
		}
		if got := botMaxConcurrentCrew(protocol.Thread{BotConfig: &protocol.BotConfig{MaxConcurrentCrew: 500}}); got != turn.MaxConcurrentCrewCap {
			t.Fatalf("over-cap value = %d, want cap %d", got, turn.MaxConcurrentCrewCap)
		}
		if got := botMaxConcurrentCrew(protocol.Thread{BotConfig: &protocol.BotConfig{MaxConcurrentCrew: 7}}); got != 7 {
			t.Fatalf("configured cap = %d", got)
		}
		if got := botMaxConcurrentCrew(protocol.Thread{BotConfig: &protocol.BotConfig{MaxConcurrentCrew: 20}}); got != 20 {
			t.Fatalf("explicit override above default = %d, want 20", got)
		}
	})

	t.Run("default cap of 10 enforced on unset captain", func(t *testing.T) {
		defBot := mkBot("DefaultCap "+suffix, nil)
		for i := 0; i < turn.DefaultMaxConcurrentCrew; i++ {
			th, err := srv.db.CreateThread(ctx, protocol.Thread{
				WorkspaceID: db.DefaultWorkspaceID, TargetID: botMachine.TargetID,
				Title: fmt.Sprintf("live-%d", i), Harness: protocol.HarnessClaudeCode,
				Status: protocol.ThreadStatusRunning, CaptainID: defBot.ID,
			})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = srv.db.DeleteThread(context.Background(), th.ID) })
		}
		_, rec := create(tokenFor(defBot), "", map[string]any{"title": "11th crew"})
		var body map[string]string
		_ = json.Unmarshal(rec.Body.Bytes(), &body)
		wantMsg := fmt.Sprintf(crewLimitMessage, 10, 10)
		if rec.Code != http.StatusTooManyRequests || body["code"] != "crew_limit" || body["error"] != wantMsg {
			t.Fatalf("11th crew on default captain: %d %s (want 429 crew_limit %q)", rec.Code, rec.Body.String(), wantMsg)
		}
	})

	t.Run("maxConcurrentCrew", func(t *testing.T) {
		limited := mkBot("Limited "+suffix, &protocol.BotConfig{MaxConcurrentCrew: 2})
		seed := func(status protocol.ThreadStatus, archived bool) protocol.Thread {
			t.Helper()
			th, err := srv.db.CreateThread(ctx, protocol.Thread{WorkspaceID: db.DefaultWorkspaceID, TargetID: botMachine.TargetID,
				Title: "seed " + string(status), Harness: protocol.HarnessClaudeCode, Status: status, CaptainID: limited.ID, Archived: archived})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = srv.db.DeleteThread(context.Background(), th.ID) })
			return th
		}
		running := seed(protocol.ThreadStatusRunning, false)
		seed(protocol.ThreadStatusAwaitingQuestion, false)
		seed(protocol.ThreadStatusIdle, false)   // idle crew do not count
		seed(protocol.ThreadStatusError, false)  // nor failed ones
		seed(protocol.ThreadStatusRunning, true) // nor archived ones
		limitedTok := tokenFor(limited)

		_, rec := create(limitedTok, "", map[string]any{"title": "over the limit"})
		var body map[string]string
		_ = json.Unmarshal(rec.Body.Bytes(), &body)
		wantMsg := fmt.Sprintf(crewLimitMessage, 2, 2)
		if rec.Code != http.StatusTooManyRequests || body["code"] != "crew_limit" || body["error"] != wantMsg ||
			wantMsg != "bot already has 2 running crew (maxConcurrentCrew=2); wait for one to finish or raise the limit" {
			t.Fatalf("at the limit: %d %s", rec.Code, rec.Body)
		}
		// The local `ton` CLI inside the bot's turn (acting-thread header) is an agent too.
		if _, rec := create("", limited.ID, map[string]any{"title": "cli over the limit", "captainId": limited.ID}); rec.Code != http.StatusTooManyRequests {
			t.Fatalf("local agent at the limit: %d %s", rec.Code, rec.Body)
		}
		// The owner is never limited.
		if _, rec := create("", "", map[string]any{"title": "owner over the limit", "captainId": limited.ID}); rec.Code != http.StatusCreated {
			t.Fatalf("owner at the limit: %d %s", rec.Code, rec.Body)
		}
		// Starting a turn on an idle crew thread is limited too (create idle, then send).
		idleCrew := seed(protocol.ThreadStatusIdle, false)
		if rec := call(limitedTok, "", http.MethodPost, "/api/threads/"+idleCrew.ID+"/turns", map[string]any{"message": "go"}); rec.Code != http.StatusTooManyRequests {
			t.Fatalf("send to idle crew at the limit: %d %s", rec.Code, rec.Body)
		}
		// One crew finishing frees a slot.
		if err := srv.db.UpdateThreadStatus(ctx, running.ID, protocol.ThreadStatusIdle); err != nil {
			t.Fatal(err)
		}
		if _, rec := create(limitedTok, "", map[string]any{"title": "below the limit"}); rec.Code != http.StatusCreated {
			t.Fatalf("below the limit: %d %s", rec.Code, rec.Body)
		}
	})

	t.Run("agent release archives crew instead of detaching into owner sidebar", func(t *testing.T) {
		capBot := mkBot("Release Guard "+suffix, nil)
		crewTh, err := srv.db.CreateThread(ctx, protocol.Thread{
			WorkspaceID: db.DefaultWorkspaceID,
			TargetID:    botMachine.TargetID,
			Title:       "finished crew",
			Harness:     protocol.HarnessClaudeCode,
			Status:      protocol.ThreadStatusIdle,
			CaptainID:   capBot.ID,
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = srv.db.DeleteThread(context.Background(), crewTh.ID) })

		// Local `ton bots release` run by the Captain itself (ActingThreadHeader = capBot.ID):
		// must archive the thread and keep captain_id so it never leaks into the owner's sidebar.
		rec := call("", capBot.ID, http.MethodDelete, "/api/bots/"+capBot.ID+"/crew/"+crewTh.ID, nil)
		if rec.Code != http.StatusNoContent {
			t.Fatalf("agent release: %d %s", rec.Code, rec.Body)
		}
		got, err := srv.db.GetThread(ctx, crewTh.ID)
		if err != nil {
			t.Fatal(err)
		}
		if !got.Archived || got.CaptainID != capBot.ID {
			t.Fatalf("agent release should archive & keep captainId, got archived=%v captainId=%q", got.Archived, got.CaptainID)
		}

		// Explicit owner release (no acting thread) still detaches if the human chose it.
		ownerCrew, err := srv.db.CreateThread(ctx, protocol.Thread{
			WorkspaceID: db.DefaultWorkspaceID,
			TargetID:    botMachine.TargetID,
			Title:       "owner detached crew",
			Harness:     protocol.HarnessClaudeCode,
			Status:      protocol.ThreadStatusIdle,
			CaptainID:   capBot.ID,
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = srv.db.DeleteThread(context.Background(), ownerCrew.ID) })
		rec = call("", "", http.MethodDelete, "/api/bots/"+capBot.ID+"/crew/"+ownerCrew.ID, nil)
		if rec.Code != http.StatusNoContent {
			t.Fatalf("owner release: %d %s", rec.Code, rec.Body)
		}
		gotOwner, err := srv.db.GetThread(ctx, ownerCrew.ID)
		if err != nil {
			t.Fatal(err)
		}
		if gotOwner.Archived || gotOwner.CaptainID != "" {
			t.Fatalf("owner release should detach, got archived=%v captainId=%q", gotOwner.Archived, gotOwner.CaptainID)
		}
	})

	t.Run("deleting a captain thread archives its crew instead of orphaning them", func(t *testing.T) {
		capBot := mkBot("Deleted Captain "+suffix, nil)
		crewTh, err := srv.db.CreateThread(ctx, protocol.Thread{
			WorkspaceID: db.DefaultWorkspaceID,
			TargetID:    botMachine.TargetID,
			Title:       "crew of a deleted captain",
			Harness:     protocol.HarnessClaudeCode,
			Status:      protocol.ThreadStatusIdle,
			CaptainID:   capBot.ID,
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = srv.db.DeleteThread(context.Background(), crewTh.ID) })

		rec := call("", "", http.MethodDelete, "/api/threads/"+capBot.ID, nil)
		if rec.Code != http.StatusNoContent {
			t.Fatalf("delete captain thread: %d %s", rec.Code, rec.Body)
		}
		got, err := srv.db.GetThread(ctx, crewTh.ID)
		if err != nil {
			t.Fatal(err)
		}
		if !got.Archived || got.CaptainID != capBot.ID {
			t.Fatalf("crew after captain delete: archived=%v captainId=%q, want archived with captainId kept", got.Archived, got.CaptainID)
		}
	})
}
