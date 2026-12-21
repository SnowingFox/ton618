package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TestConcurrentProposalsClaimDistinctKickoffs verifies concurrent proposals on the new binary:
//   - Two distinct command turns proposing concurrently each claim their own command turn (201, 201);
//   - Two concurrent proposals from the SAME command turn serialize and return the single created
//     outcome idempotently (one 201, one 200, 1 outcome, 1 pending approval, 1 started_from_chat).
func TestConcurrentProposalsClaimDistinctKickoffs(t *testing.T) {
	runCase := func(t *testing.T, kickoffCount int) {
		f := newSharingFixture(t)
		ctx := f.ctx
		ws := f.teamWS.ID
		captain := f.thread("workspace", true)

		var kickIDs []string
		var toks []string
		for i := 0; i < kickoffCount; i++ {
			k, err := f.store.CreateTurn(ctx, protocol.TurnRecord{
				ThreadID: captain.ID, UserID: f.creator.ID,
				UserMessage: fmt.Sprintf("New outcome: goal %d", i+1),
				Intent:      protocol.TurnIntentOutcomeNew, Status: protocol.TurnStatusRunning,
			})
			if err != nil {
				t.Fatal(err)
			}
			tok, err := f.authn.IssueTurnTokenForUser(ctx, ws, f.creator.ID, captain.ID, k.ID, "", "", time.Hour)
			if err != nil {
				t.Fatal(err)
			}
			kickIDs = append(kickIDs, k.ID)
			toks = append(toks, tok)
			time.Sleep(15 * time.Millisecond)
		}
		if kickoffCount == 1 {
			toks = append(toks, toks[0])
		}

		// Hold the workspace row lock so both concurrent POST /api/outcomes enter CreateOutcomeIdempotent
		// simultaneously before either commits.
		blockerTx, err := f.store.Pool().Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = blockerTx.Rollback(ctx) }()
		var wsID string
		if err := blockerTx.QueryRow(ctx, `SELECT id FROM workspaces WHERE id = $1 FOR UPDATE`, ws).Scan(&wsID); err != nil {
			t.Fatal(err)
		}

		type res struct {
			code int
			body string
			o    protocol.Outcome
		}
		results := make([]res, 2)
		var wg sync.WaitGroup
		for i := 0; i < 2; i++ {
			i := i
			wg.Add(1)
			go func() {
				defer wg.Done()
				rec := f.do(toks[i], ws, "POST", "/api/outcomes", protocol.CreateOutcomeRequest{
					Metric: fmt.Sprintf("Concurrent metric %d", i+1), Direction: "lower",
				})
				var o protocol.Outcome
				_ = json.Unmarshal(rec.Body.Bytes(), &o)
				results[i] = res{code: rec.Code, body: rec.Body.String(), o: o}
			}()
		}

		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			var waiting int
			_ = f.store.Pool().QueryRow(ctx, `
				SELECT COUNT(*) FROM pg_stat_activity
				WHERE datname = current_database() AND wait_event_type = 'Lock' AND query LIKE '%FROM workspaces WHERE id = $1 FOR UPDATE%'`).Scan(&waiting)
			if waiting >= 2 {
				break
			}
			time.Sleep(15 * time.Millisecond)
		}
		if err := blockerTx.Rollback(ctx); err != nil {
			t.Fatal(err)
		}
		wg.Wait()

		if kickoffCount == 2 {
			for i, r := range results {
				if r.code != http.StatusCreated {
					t.Fatalf("proposal %d: got %d %s, want 201", i, r.code, r.body)
				}
				if r.o.KickoffTurnID != kickIDs[i] {
					t.Fatalf("proposal %d kickoff=%q, want %q", i, r.o.KickoffTurnID, kickIDs[i])
				}
				events, err := f.store.ListOutcomeEvents(ctx, r.o.ID)
				if err != nil {
					t.Fatal(err)
				}
				started := 0
				for _, ev := range events {
					if ev.Kind == "started_from_chat" && ev.TurnID == kickIDs[i] {
						started++
					}
				}
				if started != 1 {
					t.Fatalf("proposal %d started_from_chat count=%d, want 1", i, started)
				}
			}
		} else {
			createdCount, okCount := 0, 0
			for _, r := range results {
				switch r.code {
				case http.StatusCreated:
					createdCount++
				case http.StatusOK:
					okCount++
				default:
					t.Fatalf("unexpected HTTP %d: %s", r.code, r.body)
				}
			}
			if createdCount != 1 || okCount != 1 {
				t.Fatalf("expected one 201 and one 200 idempotent replay, got 201=%d 200=%d", createdCount, okCount)
			}
			if results[0].o.ID != results[1].o.ID || results[0].o.KickoffTurnID != kickIDs[0] {
				t.Fatalf("idempotent concurrent replay returned mismatched outcomes: %+v vs %+v", results[0].o, results[1].o)
			}
			var total int
			_ = f.store.Pool().QueryRow(ctx, `SELECT COUNT(*) FROM outcomes WHERE captain_id = $1`, captain.ID).Scan(&total)
			if total != 1 {
				t.Fatalf("expected exactly 1 persisted outcome for same-turn concurrent replay, got %d", total)
			}
		}
	}

	t.Run("two_commands_two_concurrent_proposals", func(t *testing.T) { runCase(t, 2) })
	t.Run("one_command_two_concurrent_proposals_idempotent", func(t *testing.T) { runCase(t, 1) })
}

// TestOldBinaryAPIProposalsOnUpgradedSchema verifies Round 3/4 M1 & M2:
// A prior-version (f1deb8f8) HTTP writer running against the upgraded 085+086 schema (during
// hot-reload overlap or rollback) must NEVER return HTTP 500 AND must NEVER misattribute retries
// to an unrelated earlier command (e.g. unanswered storage command from 3 days ago).
func TestOldBinaryAPIProposalsOnUpgradedSchema(t *testing.T) {
	legacyCreateProposal := func(t *testing.T, f *sharingFixture, captainID, metric string) (int, protocol.Outcome, string) {
		t.Helper()
		ctx := f.ctx
		ws := f.teamWS.ID
		rec := httptest.NewRecorder()

		// 1. f1deb8f8 LatestOutcomeKickoff: excludes 'proposed' so it re-picks an already-proposed command.
		var kickoff *db.OutcomeKickoff
		var k db.OutcomeKickoff
		err := f.store.Pool().QueryRow(ctx, `
			SELECT thread_id, turn_id, steer_id, at FROM (
				SELECT t.thread_id, t.id AS turn_id, '' AS steer_id, t.started_at AS at
				FROM turns t WHERE t.thread_id = $1 AND t.intent = $2 AND t.started_at >= $3
				UNION ALL
				SELECT b.thread_id, b.turn_id, COALESCE(b.payload->>'steerId', ''), b.created_at
				FROM thread_blocks b
				WHERE b.thread_id = $1 AND b.kind = 'steer' AND b.turn_id IS NOT NULL
					AND b.payload->>'intent' = $2 AND b.created_at >= $3
			) k
			WHERE NOT EXISTS (
				SELECT 1 FROM outcomes o WHERE o.captain_id = $1 AND o.kickoff_turn_id = k.turn_id
					AND o.kickoff_steer_id = k.steer_id AND o.status NOT IN ('proposed', 'dismissed'))
			ORDER BY at DESC LIMIT 1`,
			captainID, string(protocol.TurnIntentOutcomeNew), time.Now().UTC().Add(-db.OutcomeKickoffWindow)).
			Scan(&k.ThreadID, &k.TurnID, &k.SteerID, &k.At)
		if err == nil {
			kickoff = &k
		}

		// 2. f1deb8f8 CreateOutcome transaction.
		runTx := func() (db.OutcomeState, error) {
			tx, err := f.store.Pool().Begin(ctx)
			if err != nil {
				return db.OutcomeState{}, err
			}
			defer func() { _ = tx.Rollback(ctx) }()
			if _, err := tx.Exec(ctx, `UPDATE outcomes SET status = 'dismissed', closed_at = NOW(), updated_at = NOW()
				WHERE captain_id = $1 AND status = 'proposed'`, captainID); err != nil {
				return db.OutcomeState{}, err
			}
			if _, err := tx.Exec(ctx, `UPDATE outcome_requests SET state = 'declined', decided_at = NOW(), decided_by_name = 'superseded'
				WHERE state = 'pending' AND outcome_id IN (SELECT id FROM outcomes WHERE captain_id = $1 AND status = 'dismissed')`, captainID); err != nil {
				return db.OutcomeState{}, err
			}
			var num int
			if err := tx.QueryRow(ctx, `UPDATE workspaces SET next_outcome_number = next_outcome_number + 1
				WHERE id = $1 RETURNING next_outcome_number - 1`, ws).Scan(&num); err != nil {
				return db.OutcomeState{}, err
			}
			id := uuid.NewString()
			code := fmt.Sprintf("OC-%d", num)
			now := time.Now().UTC()
			if _, err := tx.Exec(ctx, `
				INSERT INTO outcomes (id, workspace_id, captain_id, code, number, title, metric, direction, status, created_at, updated_at, goal_kind)
				VALUES ($1,$2,$3,$4,$5,$6,$6,'lower','proposed',$7,$7,'one_time')`,
				id, ws, captainID, code, num, metric, now); err != nil {
				return db.OutcomeState{}, fmt.Errorf("insert outcome: %w", err)
			}
			if kickoff != nil && kickoff.ThreadID != "" && kickoff.TurnID != "" {
				if _, err := tx.Exec(ctx, `UPDATE outcomes SET kickoff_thread_id = $2, kickoff_turn_id = $3, kickoff_steer_id = $4 WHERE id = $1`,
					id, kickoff.ThreadID, kickoff.TurnID, kickoff.SteerID); err != nil {
					return db.OutcomeState{}, fmt.Errorf("link outcome kickoff: %w", err)
				}
				raw, _ := json.Marshal(map[string]any{"threadId": kickoff.ThreadID, "turnId": kickoff.TurnID, "steerId": kickoff.SteerID})
				if _, err := tx.Exec(ctx, `INSERT INTO outcome_events (id, outcome_id, workspace_id, kind, actor_kind, actor_id,
					actor_name, summary, data, created_at) VALUES ($1,$2,$3,'started_from_chat','user','','','',$4,$5)`,
					uuid.NewString(), id, ws, raw, kickoff.At); err != nil {
					return db.OutcomeState{}, fmt.Errorf("insert outcome kickoff event: %w", err)
				}
			}
			if _, err := tx.Exec(ctx, `INSERT INTO outcome_events (id, outcome_id, workspace_id, kind, actor_kind, actor_name, created_at)
				VALUES ($1,$2,$3,'proposed','bot','Captain',$4)`, uuid.NewString(), id, ws, now); err != nil {
				return db.OutcomeState{}, err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO outcome_requests (id, outcome_id, workspace_id, kind, state, thread_id)
				VALUES ($1,$2,$3,'approve','pending',$4)`, uuid.NewString(), id, ws, captainID); err != nil {
				return db.OutcomeState{}, err
			}
			if err := tx.Commit(ctx); err != nil {
				return db.OutcomeState{}, err
			}
			return f.store.GetOutcome(ctx, ws, id)
		}

		st, err := runTx()
		if err != nil {
			writeOutcomeError(rec, err, "create outcome failed")
			return rec.Code, protocol.Outcome{}, rec.Body.String()
		}
		var buf bytes.Buffer
		_ = json.NewEncoder(&buf).Encode(st.Outcome)
		return http.StatusCreated, st.Outcome, buf.String()
	}

	for _, cmdCount := range []int{0, 1, 2} {
		cmdCount := cmdCount
		t.Run(fmt.Sprintf("commands=%d", cmdCount), func(t *testing.T) {
			f := newSharingFixture(t)
			ctx := f.ctx
			captain := f.thread("workspace", true)

			var turnIDs []string
			for i := 0; i < cmdCount; i++ {
				tr, err := f.store.CreateTurn(ctx, protocol.TurnRecord{
					ThreadID: captain.ID, UserID: f.creator.ID,
					UserMessage: fmt.Sprintf("New outcome: goal %d", i+1),
					Intent:      protocol.TurnIntentOutcomeNew, Status: protocol.TurnStatusCompleted,
				})
				if err != nil {
					t.Fatal(err)
				}
				turnIDs = append(turnIDs, tr.ID)
				time.Sleep(15 * time.Millisecond)
			}

			// 3 identical proposals via the OLD binary (1st pending + 2 retries).
			for i := 0; i < 3; i++ {
				status, _, body := legacyCreateProposal(t, f, captain.ID, "CI p90")
				if status != http.StatusCreated {
					t.Fatalf("commands=%d proposal #%d: got HTTP %d (%s), want 201 (no 500)", cmdCount, i+1, status, body)
				}
			}

			wantClaims := 0
			if cmdCount > 0 {
				wantClaims = 1
			}
			var totalOutcomes, pendingOutcomes, pendingReqs, totalClaims, distinctClaims, chatEvents, mismatched int
			if err := f.store.Pool().QueryRow(ctx, `
				SELECT
					COUNT(*),
					COUNT(*) FILTER (WHERE status = 'proposed'),
					COUNT(*) FILTER (WHERE kickoff_turn_id <> '' AND status <> 'dismissed'),
					COUNT(DISTINCT (kickoff_turn_id, kickoff_steer_id)) FILTER (WHERE kickoff_turn_id <> '' AND status <> 'dismissed')
				FROM outcomes WHERE captain_id = $1`, captain.ID).
				Scan(&totalOutcomes, &pendingOutcomes, &totalClaims, &distinctClaims); err != nil {
				t.Fatal(err)
			}
			if err := f.store.Pool().QueryRow(ctx, `
				SELECT COUNT(*) FROM outcome_requests r JOIN outcomes o ON o.id = r.outcome_id
				WHERE o.captain_id = $1 AND r.kind = 'approve' AND r.state = 'pending'`, captain.ID).Scan(&pendingReqs); err != nil {
				t.Fatal(err)
			}
			if err := f.store.Pool().QueryRow(ctx, `
				SELECT COUNT(*) FROM outcome_events e JOIN outcomes o ON o.id = e.outcome_id
				WHERE o.captain_id = $1 AND e.kind = 'started_from_chat'`, captain.ID).Scan(&chatEvents); err != nil {
				t.Fatal(err)
			}
			if err := f.store.Pool().QueryRow(ctx, `
				SELECT COUNT(*) FROM outcomes o
				WHERE o.captain_id = $1 AND o.status <> 'dismissed'
				  AND (
					(o.kickoff_turn_id <> '' AND (
						SELECT COUNT(*) FROM outcome_events e
						WHERE e.outcome_id = o.id AND e.kind = 'started_from_chat'
						  AND e.data->>'turnId' = o.kickoff_turn_id
						  AND COALESCE(e.data->>'steerId', '') = o.kickoff_steer_id
					) <> 1)
					OR (o.kickoff_turn_id = '' AND EXISTS (
						SELECT 1 FROM outcome_events e WHERE e.outcome_id = o.id AND e.kind = 'started_from_chat'
					))
				  )`, captain.ID).Scan(&mismatched); err != nil {
				t.Fatal(err)
			}

			if totalOutcomes != 3 || pendingOutcomes != 3 || pendingReqs != 3 {
				t.Fatalf("commands=%d: outcomes=%d pending=%d pendingReqs=%d, want 3/3/3", cmdCount, totalOutcomes, pendingOutcomes, pendingReqs)
			}
			if totalClaims != wantClaims || distinctClaims != wantClaims || chatEvents != wantClaims || mismatched != 0 {
				t.Fatalf("commands=%d: claims=%d distinct=%d chatEvents=%d mismatched=%d, want %d/%d/%d/0",
					cmdCount, totalClaims, distinctClaims, chatEvents, mismatched, wantClaims, wantClaims, wantClaims)
			}
			if cmdCount == 2 {
				var storageClaims, ciClaims int
				_ = f.store.Pool().QueryRow(ctx, `SELECT COUNT(*) FROM outcomes WHERE captain_id = $1 AND kickoff_turn_id = $2`, captain.ID, turnIDs[0]).Scan(&storageClaims)
				_ = f.store.Pool().QueryRow(ctx, `SELECT COUNT(*) FROM outcomes WHERE captain_id = $1 AND kickoff_turn_id = $2`, captain.ID, turnIDs[1]).Scan(&ciClaims)
				if storageClaims != 0 || ciClaims != 1 {
					t.Fatalf("M1: storageClaims=%d ciClaims=%d, want 0/1 (must never misattribute earlier command)", storageClaims, ciClaims)
				}
			}
		})
	}
}

// TestOutcomeKickoffStrictSourceBindingAndIdempotency verifies Round 4 M1 + Captain decisions (2) & (4):
//   - CI-vs-storage: proposing CI p90 three times from the CI turn creates ONE outcome linked to
//     the CI turn (idempotent retries return the same outcome) and NEVER touches the unanswered
//     storage command from 3 days earlier;
//   - Ordinary turns without an outcome_new command never steal earlier unanswered commands and
//     may intentionally create multiple unlinked open outcomes;
//   - Same-turn multiple steers without explicit steerId stay unlinked (never misattributed),
//     while explicit kickoffSteerId binds strictly and retries idempotently.
func TestOutcomeKickoffStrictSourceBindingAndIdempotency(t *testing.T) {
	t.Run("ci_vs_storage_idempotent_retry_never_misattributes", func(t *testing.T) {
		f := newSharingFixture(t)
		ctx, ws := f.ctx, f.teamWS.ID
		captain := f.thread("workspace", true)

		storageTurn, err := f.store.CreateTurn(ctx, protocol.TurnRecord{
			ThreadID: captain.ID, UserID: f.creator.ID,
			UserMessage: "New outcome: Reduce cloud storage spend",
			Intent:      protocol.TurnIntentOutcomeNew, Status: protocol.TurnStatusCompleted,
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.store.Pool().Exec(ctx, `UPDATE turns SET started_at = NOW() - interval '3 days' WHERE id = $1`, storageTurn.ID); err != nil {
			t.Fatal(err)
		}
		ciTurn, err := f.store.CreateTurn(ctx, protocol.TurnRecord{
			ThreadID: captain.ID, UserID: f.creator.ID,
			UserMessage: "New outcome: Reduce CI latency",
			Intent:      protocol.TurnIntentOutcomeNew, Status: protocol.TurnStatusRunning,
		})
		if err != nil {
			t.Fatal(err)
		}

		ciTok, err := f.authn.IssueTurnTokenForUser(ctx, ws, f.creator.ID, captain.ID, ciTurn.ID, "", "", time.Hour)
		if err != nil {
			t.Fatal(err)
		}

		var first protocol.Outcome
		for i := 0; i < 3; i++ {
			rec := f.do(ciTok, ws, "POST", "/api/outcomes", protocol.CreateOutcomeRequest{
				Metric: "CI p90", Unit: "min", Direction: "lower",
			})
			var got protocol.Outcome
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatalf("attempt %d decode: %v (%s)", i+1, err, rec.Body)
			}
			if i == 0 {
				if rec.Code != http.StatusCreated {
					t.Fatalf("attempt 1: got %d %s, want 201", rec.Code, rec.Body)
				}
				if got.KickoffTurnID != ciTurn.ID {
					t.Fatalf("attempt 1 kickoffTurnId = %q, want %q", got.KickoffTurnID, ciTurn.ID)
				}
				first = got
			} else {
				if rec.Code != http.StatusOK {
					t.Fatalf("attempt %d idempotent retry: got %d %s, want 200", i+1, rec.Code, rec.Body)
				}
				if got.ID != first.ID || got.Code != first.Code || got.KickoffTurnID != ciTurn.ID {
					t.Fatalf("attempt %d returned different outcome %+v, want %s (%s)", i+1, got, first.ID, first.Code)
				}
			}
		}

		var total, storageLinked int
		if err := f.store.Pool().QueryRow(ctx, `
			SELECT COUNT(*), COUNT(*) FILTER (WHERE kickoff_turn_id = $2)
			FROM outcomes WHERE captain_id = $1`, captain.ID, storageTurn.ID).Scan(&total, &storageLinked); err != nil {
			t.Fatal(err)
		}
		if total != 1 || storageLinked != 0 {
			t.Fatalf("M1: expected 1 outcome total and 0 linked to storageTurn, got total=%d storageLinked=%d", total, storageLinked)
		}
	})

	t.Run("plain_turn_never_steals_unanswered_command_and_allows_multi_open", func(t *testing.T) {
		f := newSharingFixture(t)
		ctx, ws := f.ctx, f.teamWS.ID
		captain := f.thread("workspace", true)

		storageTurn, err := f.store.CreateTurn(ctx, protocol.TurnRecord{
			ThreadID: captain.ID, UserID: f.creator.ID,
			UserMessage: "New outcome: Reduce cloud storage spend",
			Intent:      protocol.TurnIntentOutcomeNew, Status: protocol.TurnStatusCompleted,
		})
		if err != nil {
			t.Fatal(err)
		}
		plainTurn, err := f.store.CreateTurn(ctx, protocol.TurnRecord{
			ThreadID: captain.ID, UserID: f.creator.ID,
			UserMessage: "Propose two goals for CI and flakes",
			Status:      protocol.TurnStatusRunning,
		})
		if err != nil {
			t.Fatal(err)
		}
		plainTok, err := f.authn.IssueTurnTokenForUser(ctx, ws, f.creator.ID, captain.ID, plainTurn.ID, "", "", time.Hour)
		if err != nil {
			t.Fatal(err)
		}

		var ids []string
		for _, metric := range []string{"CI p90", "Flaky tests"} {
			rec := f.do(plainTok, ws, "POST", "/api/outcomes", protocol.CreateOutcomeRequest{Metric: metric, Direction: "lower"})
			if rec.Code != http.StatusCreated {
				t.Fatalf("plain turn propose %s: %d %s", metric, rec.Code, rec.Body)
			}
			var o protocol.Outcome
			_ = json.Unmarshal(rec.Body.Bytes(), &o)
			if o.KickoffTurnID != "" {
				t.Fatalf("plain turn proposal %s stole kickoff %q (storageTurn=%s)", metric, o.KickoffTurnID, storageTurn.ID)
			}
			ids = append(ids, o.ID)
		}
		if ids[0] == ids[1] {
			t.Fatalf("intentional separate POSTs without kickoff source must create distinct outcomes, both got %s", ids[0])
		}
	})

	t.Run("same_turn_two_steers_ambiguous_unlinked_and_explicit_steer_exact", func(t *testing.T) {
		f := newSharingFixture(t)
		ctx, ws := f.ctx, f.teamWS.ID
		captain := f.thread("workspace", true)

		turnRec, err := f.store.CreateTurn(ctx, protocol.TurnRecord{
			ThreadID: captain.ID, UserID: f.creator.ID,
			UserMessage: "Status check", Status: protocol.TurnStatusRunning,
		})
		if err != nil {
			t.Fatal(err)
		}
		for i, steerID := range []string{"steer-storage", "steer-ci"} {
			payload, _ := json.Marshal(map[string]any{"steerId": steerID, "intent": string(protocol.TurnIntentOutcomeNew)})
			if _, err := f.store.Pool().Exec(ctx, `
				INSERT INTO thread_blocks (id, thread_id, turn_id, seq, kind, payload, created_at)
				VALUES ($1, $2, $3, $4::int, 'steer', $5, NOW() + ($4::int * interval '1 second'))`,
				uuid.NewString(), captain.ID, turnRec.ID, i+1, payload); err != nil {
				t.Fatal(err)
			}
		}
		tok, err := f.authn.IssueTurnTokenForUser(ctx, ws, f.creator.ID, captain.ID, turnRec.ID, "", "", time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		// Without kickoffSteerId, a turn with 2 outcome_new steers is ambiguous -> stay unlinked.
		rec := f.do(tok, ws, "POST", "/api/outcomes", protocol.CreateOutcomeRequest{Metric: "Ambiguous CI", Direction: "lower"})
		if rec.Code != http.StatusCreated {
			t.Fatalf("ambiguous steer propose: %d %s", rec.Code, rec.Body)
		}
		var oAmbig protocol.Outcome
		_ = json.Unmarshal(rec.Body.Bytes(), &oAmbig)
		if oAmbig.KickoffTurnID != "" || oAmbig.KickoffSteerID != "" {
			t.Fatalf("ambiguous multi-steer turn must stay unlinked, got turn=%q steer=%q", oAmbig.KickoffTurnID, oAmbig.KickoffSteerID)
		}

		// With explicit kickoffSteerId="steer-ci", links strictly to steer-ci (never steer-storage) and retries idempotently.
		recCI := f.do(tok, ws, "POST", "/api/outcomes", protocol.CreateOutcomeRequest{
			Metric: "CI p90", Direction: "lower", KickoffSteerID: "steer-ci",
		})
		if recCI.Code != http.StatusCreated {
			t.Fatalf("explicit steer propose: %d %s", recCI.Code, recCI.Body)
		}
		var oCI protocol.Outcome
		_ = json.Unmarshal(recCI.Body.Bytes(), &oCI)
		if oCI.KickoffTurnID != turnRec.ID || oCI.KickoffSteerID != "steer-ci" {
			t.Fatalf("explicit steer kickoff = (%q, %q), want (%q, steer-ci)", oCI.KickoffTurnID, oCI.KickoffSteerID, turnRec.ID)
		}
		recCIRetry := f.do(tok, ws, "POST", "/api/outcomes", protocol.CreateOutcomeRequest{
			Metric: "CI p90", Direction: "lower", KickoffSteerID: "steer-ci",
		})
		if recCIRetry.Code != http.StatusOK {
			t.Fatalf("explicit steer retry: got %d %s, want 200", recCIRetry.Code, recCIRetry.Body)
		}
		var oCIRetry protocol.Outcome
		_ = json.Unmarshal(recCIRetry.Body.Bytes(), &oCIRetry)
		if oCIRetry.ID != oCI.ID {
			t.Fatalf("explicit steer retry returned %s, want %s", oCIRetry.ID, oCI.ID)
		}
		var storageClaims int
		_ = f.store.Pool().QueryRow(ctx, `SELECT COUNT(*) FROM outcomes WHERE captain_id = $1 AND kickoff_steer_id = 'steer-storage'`, captain.ID).Scan(&storageClaims)
		if storageClaims != 0 {
			t.Fatalf("steer-storage was misattributed (count=%d)", storageClaims)
		}
	})
}

// TestDismissStopCreateRaceReturns409Never500OrReclaim verifies Round 4 M2:
// When Dismiss and Stop race on the same proposed outcome (and a replacement proposal is created
// after Dismiss), BOTH schedules must leave the original dismissed, return 409 (never 200 or 500)
// to the stale Stop without writing a stopped event, and let the replacement keep the CI command.
func TestDismissStopCreateRaceReturns409Never500OrReclaim(t *testing.T) {
	for _, schedule := range []string{"stop_before_replacement", "replacement_before_stop"} {
		schedule := schedule
		t.Run(schedule, func(t *testing.T) {
			f := newSharingFixture(t)
			ctx, ws := f.ctx, f.teamWS.ID
			captain := f.thread("workspace", true)

			storageTurn, err := f.store.CreateTurn(ctx, protocol.TurnRecord{
				ThreadID: captain.ID, UserID: f.creator.ID,
				UserMessage: "New outcome: Reduce cloud storage spend",
				Intent:      protocol.TurnIntentOutcomeNew, Status: protocol.TurnStatusCompleted,
			})
			if err != nil {
				t.Fatal(err)
			}
			ciTurn, err := f.store.CreateTurn(ctx, protocol.TurnRecord{
				ThreadID: captain.ID, UserID: f.creator.ID,
				UserMessage: "New outcome: Reduce CI latency",
				Intent:      protocol.TurnIntentOutcomeNew, Status: protocol.TurnStatusRunning,
			})
			if err != nil {
				t.Fatal(err)
			}
			ciTok, err := f.authn.IssueTurnTokenForUser(ctx, ws, f.creator.ID, captain.ID, ciTurn.ID, "", "", time.Hour)
			if err != nil {
				t.Fatal(err)
			}

			rec1 := f.do(ciTok, ws, "POST", "/api/outcomes", protocol.CreateOutcomeRequest{Metric: "CI p90", Direction: "lower"})
			if rec1.Code != http.StatusCreated {
				t.Fatalf("initial propose: %d %s", rec1.Code, rec1.Body)
			}
			var orig protocol.Outcome
			_ = json.Unmarshal(rec1.Body.Bytes(), &orig)
			if orig.KickoffTurnID != ciTurn.ID {
				t.Fatalf("orig kickoff = %q, want %q", orig.KickoffTurnID, ciTurn.ID)
			}

			// Hold FOR UPDATE on the outcome row while launching a concurrent Stop so Stop passes
			// its pre-lock loadOutcome check (seeing status='proposed') and waits on the row lock.
			blockerTx, err := f.store.Pool().Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = blockerTx.Rollback(ctx) }()
			var lockedID string
			if err := blockerTx.QueryRow(ctx, `SELECT id FROM outcomes WHERE id = $1 FOR UPDATE`, orig.ID).Scan(&lockedID); err != nil {
				t.Fatal(err)
			}

			stopCh := make(chan *httptest.ResponseRecorder, 1)
			go func() {
				stopCh <- f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+orig.ID+"/stop", nil)
			}()

			deadline := time.Now().Add(3 * time.Second)
			for time.Now().Before(deadline) {
				var waiting int
				_ = f.store.Pool().QueryRow(ctx, `
					SELECT COUNT(*) FROM pg_stat_activity
					WHERE datname = current_database() AND wait_event_type = 'Lock' AND query LIKE '%FROM outcomes WHERE id = $1 FOR UPDATE%'`).Scan(&waiting)
				if waiting >= 1 {
					break
				}
				time.Sleep(15 * time.Millisecond)
			}

			// Transition orig to dismissed inside blockerTx (modeling Dismiss committing first).
			if _, err := blockerTx.Exec(ctx, `UPDATE outcome_requests SET state = 'declined', decided_at = NOW(), decided_by_name = 'Owner'
				WHERE outcome_id = $1 AND state = 'pending'`, orig.ID); err != nil {
				t.Fatal(err)
			}
			if _, err := blockerTx.Exec(ctx, `UPDATE outcomes SET status = 'dismissed', closed_at = NOW(), updated_at = NOW() WHERE id = $1`, orig.ID); err != nil {
				t.Fatal(err)
			}

			var repl protocol.Outcome
			if schedule == "replacement_before_stop" {
				replID := uuid.NewString()
				if _, err := blockerTx.Exec(ctx, `
					INSERT INTO outcomes (id, workspace_id, captain_id, code, number, title, metric, direction, status,
						kickoff_thread_id, kickoff_turn_id, kickoff_steer_id, goal_kind)
					VALUES ($1, $2, $3, 'OC-8888', 8888, 'CI p90 v2', 'CI p90 v2', 'lower', 'proposed', $3, $4, '', 'one_time')`,
					replID, ws, captain.ID, ciTurn.ID); err != nil {
					t.Fatal(err)
				}
				if err := blockerTx.Commit(ctx); err != nil {
					t.Fatal(err)
				}
				stopRec := <-stopCh
				if stopRec.Code != http.StatusConflict {
					t.Fatalf("M2 (%s): stale Stop after Dismiss+Create returned %d (%s), want 409 (never 500)", schedule, stopRec.Code, stopRec.Body)
				}
				stRepl, err := f.store.GetOutcome(ctx, ws, replID)
				if err != nil {
					t.Fatal(err)
				}
				repl = stRepl.Outcome
			} else {
				if err := blockerTx.Commit(ctx); err != nil {
					t.Fatal(err)
				}
				stopRec := <-stopCh
				if stopRec.Code != http.StatusConflict {
					t.Fatalf("M2 (%s): stale Stop returned %d (%s), want 409", schedule, stopRec.Code, stopRec.Body)
				}
				rec2 := f.do(ciTok, ws, "POST", "/api/outcomes", protocol.CreateOutcomeRequest{Metric: "CI p90 v2", Direction: "lower"})
				if rec2.Code != http.StatusCreated {
					t.Fatalf("replacement propose: %d %s", rec2.Code, rec2.Body)
				}
				_ = json.Unmarshal(rec2.Body.Bytes(), &repl)
			}

			stOrig, err := f.store.GetOutcome(ctx, ws, orig.ID)
			if err != nil || stOrig.Outcome.Status != protocol.OutcomeDismissed {
				t.Fatalf("M2: original status = %s (%v), want dismissed", stOrig.Outcome.Status, err)
			}
			origEvents, _ := f.store.ListOutcomeEvents(ctx, orig.ID)
			for _, ev := range origEvents {
				if ev.Kind == "stopped" {
					t.Fatalf("M2: stale Stop appended a stopped event on dismissed outcome: %+v", ev)
				}
			}
			if repl.KickoffTurnID != ciTurn.ID {
				t.Fatalf("M2: replacement kickoff = %q, want ciTurn %q (storageTurn=%q)", repl.KickoffTurnID, ciTurn.ID, storageTurn.ID)
			}
			var storageLinked int
			_ = f.store.Pool().QueryRow(ctx, `SELECT COUNT(*) FROM outcomes WHERE kickoff_turn_id = $1`, storageTurn.ID).Scan(&storageLinked)
			if storageLinked != 0 {
				t.Fatalf("M2: storageTurn was misattributed (count=%d)", storageLinked)
			}
		})
	}
}

// TestMixedVersionDismissOldStopCreateBothOrders verifies Round 5 M1:
// When a stale OLD-binary (e2ebaef5) Stop (which updates status without AllowedStatuses and maps
// SQLSTATE 23505 -> 409 outcome_open) races with the NEW router's Dismiss and replacement Create,
// BOTH orders must reject the old Stop with 409, leave the original dismissed with zero stopped
// events, produce one pending replacement owning CI, and leave unrelated storage untouched.
func TestMixedVersionDismissOldStopCreateBothOrders(t *testing.T) {
	// legacyStopWrite mirrors e2ebaef5 repo_outcome_lifecycle.go:68-231 + handlers_outcomes.go:79-80
	// after the old Stop handler already passed its pre-lock loadOutcome check (seeing status='proposed').
	legacyStopWrite := func(t *testing.T, f *sharingFixture, outcomeID string) int {
		t.Helper()
		ctx := f.ctx
		tx, err := f.store.Pool().Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(ctx) }()
		var ws string
		if err := tx.QueryRow(ctx, `SELECT workspace_id FROM outcomes WHERE id = $1 FOR UPDATE`, outcomeID).Scan(&ws); err != nil {
			return http.StatusNotFound
		}
		if _, err := tx.Exec(ctx, `UPDATE outcomes SET updated_at = NOW(), status = 'stopped', closed_at = COALESCE(closed_at, NOW()) WHERE id = $1`, outcomeID); err != nil {
			// Exact e2ebaef5 mapping: isUniqueViolation(err) -> ErrOutcomeOpen -> 409 Conflict!
			if strings.Contains(err.Error(), "SQLSTATE 23505") {
				return http.StatusConflict
			}
			return http.StatusInternalServerError
		}
		if _, err := tx.Exec(ctx, `INSERT INTO outcome_events (id, outcome_id, workspace_id, kind, actor_kind, actor_name)
			VALUES ($1, $2, $3, 'stopped', 'user', 'Owner')`, uuid.NewString(), outcomeID, ws); err != nil {
			return http.StatusInternalServerError
		}
		if err := tx.Commit(ctx); err != nil {
			return http.StatusInternalServerError
		}
		return http.StatusOK
	}

	for _, order := range []string{"old_stop_before_new_create", "new_create_before_old_stop"} {
		order := order
		t.Run(order, func(t *testing.T) {
			f := newSharingFixture(t)
			ctx, ws := f.ctx, f.teamWS.ID
			captain := f.thread("workspace", true)

			storageTurn, err := f.store.CreateTurn(ctx, protocol.TurnRecord{
				ThreadID: captain.ID, UserID: f.creator.ID,
				UserMessage: "New outcome: Reduce cloud storage spend",
				Intent:      protocol.TurnIntentOutcomeNew, Status: protocol.TurnStatusCompleted,
			})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := f.store.Pool().Exec(ctx, `UPDATE turns SET started_at = NOW() - interval '3 days' WHERE id = $1`, storageTurn.ID); err != nil {
				t.Fatal(err)
			}
			ciTurn, err := f.store.CreateTurn(ctx, protocol.TurnRecord{
				ThreadID: captain.ID, UserID: f.creator.ID,
				UserMessage: "New outcome: Reduce CI latency",
				Intent:      protocol.TurnIntentOutcomeNew, Status: protocol.TurnStatusRunning,
			})
			if err != nil {
				t.Fatal(err)
			}
			ciTok, err := f.authn.IssueTurnTokenForUser(ctx, ws, f.creator.ID, captain.ID, ciTurn.ID, "", "", time.Hour)
			if err != nil {
				t.Fatal(err)
			}

			// 1. Initial proposal on CI turn.
			rec1 := f.do(ciTok, ws, "POST", "/api/outcomes", protocol.CreateOutcomeRequest{Metric: "CI p90", Direction: "lower"})
			if rec1.Code != http.StatusCreated {
				t.Fatalf("initial propose: %d %s", rec1.Code, rec1.Body)
			}
			var orig protocol.Outcome
			_ = json.Unmarshal(rec1.Body.Bytes(), &orig)

			// 2. Old Stop loaded orig while status='proposed'; meanwhile New router runs Dismiss -> 200.
			disRec := f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+orig.ID+"/dismiss", nil)
			if disRec.Code != http.StatusOK {
				t.Fatalf("dismiss: %d %s", disRec.Code, disRec.Body)
			}

			var repl protocol.Outcome
			if order == "old_stop_before_new_create" {
				// Old Stop resumes BEFORE replacement Create!
				oldStopCode := legacyStopWrite(t, f, orig.ID)
				if oldStopCode != http.StatusConflict {
					t.Fatalf("M1 (%s): stale old Stop returned %d, want 409", order, oldStopCode)
				}
				rec2 := f.do(ciTok, ws, "POST", "/api/outcomes", protocol.CreateOutcomeRequest{Metric: "CI p90 v2", Direction: "lower"})
				if rec2.Code != http.StatusCreated {
					t.Fatalf("M1 (%s): replacement Create returned %d (%s), want 201", order, rec2.Code, rec2.Body)
				}
				_ = json.Unmarshal(rec2.Body.Bytes(), &repl)
			} else {
				rec2 := f.do(ciTok, ws, "POST", "/api/outcomes", protocol.CreateOutcomeRequest{Metric: "CI p90 v2", Direction: "lower"})
				if rec2.Code != http.StatusCreated {
					t.Fatalf("M1 (%s): replacement Create returned %d (%s), want 201", order, rec2.Code, rec2.Body)
				}
				_ = json.Unmarshal(rec2.Body.Bytes(), &repl)
				oldStopCode := legacyStopWrite(t, f, orig.ID)
				if oldStopCode != http.StatusConflict {
					t.Fatalf("M1 (%s): stale old Stop returned %d, want 409", order, oldStopCode)
				}
			}

			if repl.ID == orig.ID || repl.Status != protocol.OutcomeProposed || repl.PendingApproval == nil || repl.KickoffTurnID != ciTurn.ID {
				t.Fatalf("M1 (%s): bad replacement %+v (orig=%s ciTurn=%s)", order, repl, orig.ID, ciTurn.ID)
			}
			stOrig, err := f.store.GetOutcome(ctx, ws, orig.ID)
			if err != nil || stOrig.Outcome.Status != protocol.OutcomeDismissed {
				t.Fatalf("M1 (%s): original status = %s (%v), want dismissed", order, stOrig.Outcome.Status, err)
			}
			origEvents, _ := f.store.ListOutcomeEvents(ctx, orig.ID)
			for _, ev := range origEvents {
				if ev.Kind == "stopped" {
					t.Fatalf("M1 (%s): dismissed original gained a stopped event: %+v", order, ev)
				}
			}
			var storageLinked int
			_ = f.store.Pool().QueryRow(ctx, `SELECT COUNT(*) FROM outcomes WHERE kickoff_turn_id = $1`, storageTurn.ID).Scan(&storageLinked)
			if storageLinked != 0 {
				t.Fatalf("M1 (%s): storageTurn was misattributed (count=%d)", order, storageLinked)
			}
		})
	}
}

// TestStaleBudgetRequestAfterStopReturns409AndNeverReopens verifies Round 5 M2:
// A captain's budget request that loaded a scoping outcome before Stop committed must fail
// atomically with 409 Conflict (no pending request, no budget_requested event, no reopening to
// awaiting_approval) in both 1-outcome and 2-outcome schedules, and legacy old-binary writes must
// also leave zero pending requests and keep the stopped outcome closed.
func TestStaleBudgetRequestAfterStopReturns409AndNeverReopens(t *testing.T) {
	for _, withSecondOutcome := range []bool{false, true} {
		name := "one_outcome"
		if withSecondOutcome {
			name = "two_outcomes"
		}
		t.Run(name, func(t *testing.T) {
			f := newSharingFixture(t)
			ctx, ws := f.ctx, f.teamWS.ID
			captain := f.thread("workspace", true)
			capTok, err := f.authn.IssueTurnTokenForUser(ctx, ws, f.creator.ID, captain.ID, "tu-bud-race-"+randomHex(3), "", "", time.Hour)
			if err != nil {
				t.Fatal(err)
			}

			// Create a scoping outcome.
			rec1 := f.do(f.creatorTok, ws, "POST", "/api/outcomes", protocol.CreateOutcomeRequest{
				CaptainID: captain.ID, Metric: "CI p90", Direction: "lower", Status: "scoping",
			})
			if rec1.Code != http.StatusCreated {
				t.Fatalf("create scoping: %d %s", rec1.Code, rec1.Body)
			}
			var oc1 protocol.Outcome
			_ = json.Unmarshal(rec1.Body.Bytes(), &oc1)

			// Hold FOR UPDATE on oc1 while launching a concurrent budget request so the handler
			// passes loadOutcome (seeing status='scoping') and blocks on the outcome row lock.
			blockerTx, err := f.store.Pool().Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = blockerTx.Rollback(ctx) }()
			var lockedID string
			if err := blockerTx.QueryRow(ctx, `SELECT id FROM outcomes WHERE id = $1 FOR UPDATE`, oc1.ID).Scan(&lockedID); err != nil {
				t.Fatal(err)
			}

			budCh := make(chan *httptest.ResponseRecorder, 1)
			go func() {
				budCh <- f.do(capTok, ws, "POST", "/api/outcomes/"+oc1.ID+"/budget/request", protocol.RequestOutcomeBudgetRequest{
					OneTimeUSD: 40, Reason: "plan tasks",
				})
			}()

			// Wait until the budget request is waiting on the FOR UPDATE lock (passed loadOutcome!).
			deadline := time.Now().Add(3 * time.Second)
			for time.Now().Before(deadline) {
				var waiting int
				_ = f.store.Pool().QueryRow(ctx, `
					SELECT COUNT(*) FROM pg_stat_activity
					WHERE datname = current_database() AND wait_event_type = 'Lock' AND query LIKE '%FROM outcomes WHERE id = $1 FOR UPDATE%'`).Scan(&waiting)
				if waiting >= 1 {
					break
				}
				time.Sleep(15 * time.Millisecond)
			}

			// Owner stops oc1 inside blockerTx, then commits.
			if _, err := blockerTx.Exec(ctx, `UPDATE outcomes SET status = 'stopped', closed_at = NOW(), updated_at = NOW() WHERE id = $1`, oc1.ID); err != nil {
				t.Fatal(err)
			}
			if withSecondOutcome {
				if _, err := blockerTx.Exec(ctx, `
					INSERT INTO outcomes (id, workspace_id, captain_id, code, number, title, metric, direction, status, goal_kind)
					VALUES ($1, $2, $3, 'OC-9002', 9002, 'Second goal', 'Second goal', 'lower', 'scoping', 'one_time')`,
					uuid.NewString(), ws, captain.ID); err != nil {
					t.Fatal(err)
				}
			}
			if err := blockerTx.Commit(ctx); err != nil {
				t.Fatal(err)
			}

			budRec := <-budCh
			if budRec.Code != http.StatusConflict {
				t.Fatalf("M2 (%s): stale budget request after Stop returned %d (%s), want 409", name, budRec.Code, budRec.Body)
			}

			// oc1 MUST remain stopped with closedAt set, ZERO pending requests, ZERO budget_requested events!
			st1, err := f.store.GetOutcome(ctx, ws, oc1.ID)
			if err != nil {
				t.Fatal(err)
			}
			if st1.Outcome.Status != protocol.OutcomeStopped || st1.Outcome.ClosedAt == "" {
				t.Fatalf("M2 (%s): oc1 reopened or lost closedAt: status=%s closedAt=%q", name, st1.Outcome.Status, st1.Outcome.ClosedAt)
			}
			var pendingCount int
			_ = f.store.Pool().QueryRow(ctx, `SELECT COUNT(*) FROM outcome_requests WHERE outcome_id = $1 AND state = 'pending'`, oc1.ID).Scan(&pendingCount)
			if pendingCount != 0 {
				t.Fatalf("M2 (%s): stale budget request left %d pending request(s) on stopped outcome", name, pendingCount)
			}
			events, _ := f.store.ListOutcomeEvents(ctx, oc1.ID)
			for _, ev := range events {
				if ev.Kind == "budget_requested" {
					t.Fatalf("M2 (%s): stale budget request wrote budget_requested event on stopped outcome: %+v", name, ev)
				}
			}
			openList, err := f.store.ListOpenOutcomesForCaptain(ctx, captain.ID)
			if err != nil {
				t.Fatal(err)
			}
			wantOpen := 0
			if withSecondOutcome {
				wantOpen = 1
			}
			if len(openList) != wantOpen {
				t.Fatalf("M2 (%s): open outcomes = %d, want %d", name, len(openList), wantOpen)
			}
		})
	}

	t.Run("old_binary_stale_budget_request_on_stopped_outcome", func(t *testing.T) {
		// Pins the accepted legacy drain-window behaviour (e2ebaef5 handlers_outcome_budget.go:185-198):
		// an old-binary stale budget request that loaded status='scoping' before Stop runs
		// CreateOutcomeRequest (writes 1 request row + 1 budget_requested Activity event), discards
		// the 23505 from UpdateOutcome(awaiting_approval), and returns HTTP 200. Triggers #2 and #4 in
		// migration 085 guarantee: HTTP 200 (no 500), status unchanged ('stopped', closedAt kept),
		// 0 pending requests, 1 declined request row (decided_by_name='closed'), and 1 Activity event.
		f := newSharingFixture(t)
		ctx, ws := f.ctx, f.teamWS.ID
		captain := f.thread("workspace", true)
		st1, err := f.store.CreateOutcome(ctx, db.NewOutcome{
			WorkspaceID: ws, CaptainID: captain.ID, Metric: "Old stopped", Direction: "lower", Status: protocol.OutcomeScoping,
		})
		if err != nil {
			t.Fatal(err)
		}
		if rec := f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+st1.Outcome.ID+"/stop", nil); rec.Code != http.StatusOK {
			t.Fatalf("stop: %d %s", rec.Code, rec.Body)
		}

		// Mirror e2ebaef5 handleRequestOutcomeBudget post-loadOutcome path (lines 185-198).
		legacyStaleBudgetRequest := func() (int, protocol.Outcome) {
			rec := httptest.NewRecorder()
			if _, err := f.store.CreateOutcomeRequest(ctx, st1.Outcome.ID, "budget", map[string]any{
				"oneTimeUsd": 40.0, "reason": "plan tasks",
			}, captain.ID, "", &db.OutcomeEventInput{
				Kind: "budget_requested", Summary: "plan tasks",
				Data: map[string]any{"oneTimeUsd": 40.0},
			}); err != nil {
				writeOutcomeError(rec, err, "outcome not found")
				return rec.Code, protocol.Outcome{}
			}
			// e2ebaef5 line 195 discards the UpdateOutcome error (`_ = s.db.UpdateOutcome(...)`).
			next := protocol.OutcomeAwaitingApproval
			updateErr := f.store.UpdateOutcome(ctx, st1.Outcome.ID, db.OutcomeUpdate{Status: &next})
			if updateErr == nil || !strings.Contains(updateErr.Error(), "SQLSTATE 23505") {
				t.Fatalf("expected 23505 blocking stopped -> awaiting_approval, got %v", updateErr)
			}
			reloaded, err := f.store.GetOutcome(ctx, ws, st1.Outcome.ID)
			if err != nil {
				writeOutcomeError(rec, err, "outcome not found")
				return rec.Code, protocol.Outcome{}
			}
			writeJSON(rec, http.StatusOK, reloaded.Outcome)
			var out protocol.Outcome
			_ = json.Unmarshal(rec.Body.Bytes(), &out)
			return rec.Code, out
		}

		httpCode, resp := legacyStaleBudgetRequest()
		if httpCode != http.StatusOK {
			t.Fatalf("legacy stale budget request HTTP = %d, want 200 (no 500)", httpCode)
		}
		if resp.Status != protocol.OutcomeStopped || resp.ClosedAt == "" || resp.Budget.PendingRequest != nil {
			t.Fatalf("legacy stale budget response = status:%s closedAt:%q pending:%+v, want stopped/closed/nil",
				resp.Status, resp.ClosedAt, resp.Budget.PendingRequest)
		}

		var pending, declinedClosed int
		if err := f.store.Pool().QueryRow(ctx, `
			SELECT
				COUNT(*) FILTER (WHERE state = 'pending'),
				COUNT(*) FILTER (WHERE state = 'declined' AND decided_by_name = 'closed')
			FROM outcome_requests WHERE outcome_id = $1 AND kind = 'budget'`, st1.Outcome.ID).
			Scan(&pending, &declinedClosed); err != nil {
			t.Fatal(err)
		}
		if pending != 0 || declinedClosed != 1 {
			t.Fatalf("budget requests: pending=%d declined(closed)=%d, want 0 and 1", pending, declinedClosed)
		}
		events, err := f.store.ListOutcomeEvents(ctx, st1.Outcome.ID)
		if err != nil {
			t.Fatal(err)
		}
		budgetEvents := 0
		for _, ev := range events {
			if ev.Kind == "budget_requested" {
				budgetEvents++
			}
		}
		if budgetEvents != 1 {
			t.Fatalf("budget_requested Activity events = %d, want 1", budgetEvents)
		}
	})
}
