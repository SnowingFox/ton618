package db_test

import (
	"context"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TON-304: multi-byte CJK/emoji notes exceeding 2000 bytes (including cases where byte offset 2000
// splits a multi-byte UTF-8 sequence) must truncate on rune boundaries without SQLSTATE 22021 in
// RecordOutcomeReading, EditOutcomeReading, and insertReadingWithEventTx (baseline transition).
func TestOutcomeReadingNotesUTF8Truncation(t *testing.T) {
	store := openIssuesTestStore(t)
	ctx := context.Background()
	suffix := uuid.NewString()[:6]

	capThread, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID:     db.DefaultWorkspaceID,
		TargetID:        db.DefaultLocalTargetID,
		Title:           "UTF8 Captain " + suffix,
		IsCaptain:       true,
		CreatedByUserID: db.DefaultUserID,
		Harness:         protocol.HarnessClaudeCode,
	})
	if err != nil {
		t.Fatalf("CreateThread: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), capThread.ID) })

	// 1999 ASCII bytes + CJK/emoji => byte index 2000 falls strictly INSIDE the 3-byte '中' rune.
	// Previously note[:2000] sliced the first byte of '中', causing Postgres SQLSTATE 22021.
	splitBoundaryNote := strings.Repeat("a", 1999) + strings.Repeat("中🚀", 50)
	longCJKNote := strings.Repeat("测🎯", 1200) // 2400 runes, ~8400 bytes

	baseline := 10.0
	target := 20.0
	out, err := store.CreateOutcome(ctx, db.NewOutcome{
		WorkspaceID: db.DefaultWorkspaceID,
		CaptainID:   capThread.ID,
		Title:       "UTF-8 test " + suffix,
		Metric:      "score",
		Direction:   "higher",
		Baseline:    &baseline,
		Target:      &target,
		Kind:        protocol.OutcomeKindOneTime,
		Status:      protocol.OutcomeProposed,
	})
	if err != nil {
		t.Fatalf("CreateOutcome: %v", err)
	}
	outID := out.Outcome.ID
	t.Cleanup(func() { _, _ = store.Pool().Exec(context.Background(), `DELETE FROM outcomes WHERE id = $1`, outID) })

	// 1. RecordOutcomeReading at exact multi-byte split boundary.
	r1, err := store.RecordOutcomeReading(ctx, outID, 12.5, splitBoundaryNote, "manual", time.Now().UTC())
	if err != nil {
		t.Fatalf("RecordOutcomeReading (split boundary): %v", err)
	}
	if !utf8.ValidString(r1.Note) || utf8.RuneCountInString(r1.Note) != 2000 {
		t.Fatalf("r1.Note invalid or wrong rune count: valid=%v runes=%d bytes=%d", utf8.ValidString(r1.Note), utf8.RuneCountInString(r1.Note), len(r1.Note))
	}

	// 2. RecordOutcomeReading with pure multi-byte CJK+emoji > 2000 runes.
	r2, err := store.RecordOutcomeReading(ctx, outID, 15.0, longCJKNote, "manual", time.Now().UTC().Add(time.Second))
	if err != nil {
		t.Fatalf("RecordOutcomeReading (long CJK/emoji): %v", err)
	}
	if !utf8.ValidString(r2.Note) || utf8.RuneCountInString(r2.Note) != 2000 {
		t.Fatalf("r2.Note invalid or wrong rune count: valid=%v runes=%d", utf8.ValidString(r2.Note), utf8.RuneCountInString(r2.Note))
	}

	// 3. EditOutcomeReading must also cap at 2000 runes and preserve valid UTF-8.
	edited := "  " + longCJKNote + "  "
	if err := store.EditOutcomeReading(ctx, outID, r1.ID, nil, &edited, nil, false); err != nil {
		t.Fatalf("EditOutcomeReading (long CJK/emoji): %v", err)
	}
	readings, err := store.ListOutcomeReadings(ctx, outID)
	if err != nil {
		t.Fatalf("ListOutcomeReadings: %v", err)
	}
	foundEdited := false
	for _, r := range readings {
		if !utf8.ValidString(r.Note) {
			t.Fatalf("reading %s note is not valid UTF-8", r.ID)
		}
		if r.ID == r1.ID {
			foundEdited = true
			if utf8.RuneCountInString(r.Note) != 2000 {
				t.Fatalf("edited reading rune count = %d, want 2000", utf8.RuneCountInString(r.Note))
			}
		}
	}
	if !foundEdited {
		t.Fatal("edited reading not found")
	}

	// 4. insertReadingWithEventTx path (baseline recorded when approving an outcome whose proof
	// has a multi-byte UTF-8 character straddling byte 2000).
	cap2, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID:     db.DefaultWorkspaceID,
		TargetID:        db.DefaultLocalTargetID,
		Title:           "UTF8 Captain 2 " + suffix,
		IsCaptain:       true,
		CreatedByUserID: db.DefaultUserID,
		Harness:         protocol.HarnessClaudeCode,
	})
	if err != nil {
		t.Fatalf("CreateThread 2: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), cap2.ID) })

	out2, err := store.CreateOutcome(ctx, db.NewOutcome{
		WorkspaceID: db.DefaultWorkspaceID,
		CaptainID:   cap2.ID,
		Title:       "UTF-8 baseline " + suffix,
		Metric:      "score2",
		Direction:   "higher",
		Kind:        protocol.OutcomeKindOneTime,
		Status:      protocol.OutcomeProposed,
	})
	if err != nil {
		t.Fatalf("CreateOutcome 2: %v", err)
	}
	out2ID := out2.Outcome.ID
	t.Cleanup(func() { _, _ = store.Pool().Exec(context.Background(), `DELETE FROM outcomes WHERE id = $1`, out2ID) })
	// Set baseline + multi-byte proof directly, then run DecideOutcomeTransition with EvalBaselineAndTarget.
	if _, err := store.Pool().Exec(ctx, `UPDATE outcomes SET baseline = $2, target = $3, proof = $4 WHERE id = $1`,
		out2ID, baseline, target, splitBoundaryNote); err != nil {
		t.Fatalf("seed outcome 2 proof: %v", err)
	}
	if _, err := store.DecideOutcomeTransition(ctx, db.DecideOutcomeTransitionInput{
		OutcomeID:             out2ID,
		AllowedStatuses:       []protocol.OutcomeStatus{protocol.OutcomeProposed},
		Accept:                true,
		EvalBaselineAndTarget: true,
	}); err != nil {
		t.Fatalf("DecideOutcomeTransition (insertReadingWithEventTx with multi-byte proof): %v", err)
	}
	r2List, err := store.ListOutcomeReadings(ctx, out2ID)
	if err != nil || len(r2List) != 1 {
		t.Fatalf("ListOutcomeReadings(out2) = %d, %v", len(r2List), err)
	}
	if !utf8.ValidString(r2List[0].Note) || utf8.RuneCountInString(r2List[0].Note) != 2000 {
		t.Fatalf("baseline reading note invalid: valid=%v runes=%d", utf8.ValidString(r2List[0].Note), utf8.RuneCountInString(r2List[0].Note))
	}
	evs, err := store.ListOutcomeEvents(ctx, out2ID)
	if err != nil {
		t.Fatalf("ListOutcomeEvents: %v", err)
	}
	for _, ev := range evs {
		if !utf8.ValidString(ev.Summary) {
			t.Fatalf("event %s summary is not valid UTF-8", ev.ID)
		}
	}
}
