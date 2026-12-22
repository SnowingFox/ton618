package db_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TON-272: Verify atomic Postgres admission primitives (AdmitCreateCloudSandbox,
// ClaimNextCloudService, AdmitResumeCloudSandbox) under concurrent load.
func TestCloudAdmissionAtomicWorkspaceAndServiceLimits(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()
	suffix := uuid.NewString()[:8]

	ws, err := store.CreateWorkspace(ctx, protocol.Workspace{
		Name: "admit-" + suffix, Slug: "admit-" + suffix,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, ws.ID) })

	svcA := "svc_admit_a_" + suffix
	svcB := "svc_admit_b_" + suffix
	for i, id := range []string{svcA, svcB} {
		if _, err := store.UpsertCloudService(ctx, db.CloudServiceRow{
			ID: id, Name: id, Provider: "fake", Enabled: true, Priority: i, MaxRunning: 1, Source: "db", Config: json.RawMessage(`{}`),
		}, false); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE workspace_id = $1`, ws.ID)
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM cloud_services WHERE id IN ($1,$2)`, svcA, svcB)
	})

	cands := []db.CloudServiceAdmission{
		{ServiceID: svcA, Provider: "fake", MaxRunning: 1},
		{ServiceID: svcB, Provider: "fake", MaxRunning: 1},
	}

	// 1) 4 concurrent creates with workspace MaxRunning=2 and per-service MaxRunning=1 each:
	//    must admit exactly 2 (1 on svcA, 1 on svcB) and refuse 2 as failed rows (never 'requested').
	start := make(chan struct{})
	var wg sync.WaitGroup
	var admittedA, admittedB, refusedWS atomic.Int32
	admittedIDs := make([]string, 0, 2)
	var idMu sync.Mutex

	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			row := db.CloudSandboxRow{
				ID:          fmt.Sprintf("sbx_adm_%s_%d", suffix, idx),
				RequestID:   fmt.Sprintf("req_adm_%s_%d", suffix, idx),
				WorkspaceID: ws.ID,
				Kind:        string(protocol.CloudSandboxKindPrebuild),
				RequestedAt: time.Now().UTC(),
			}
			out, err := store.AdmitCreateCloudSandbox(ctx, row, db.CloudLimits{WorkspaceRunning: 2}, cands,
				db.CloudEventRow{Type: protocol.CloudEventRequested},
				db.CloudEventRow{Type: protocol.CloudEventCreating})
			if err != nil {
				t.Errorf("AdmitCreateCloudSandbox[%d]: %v", idx, err)
				return
			}
			if out.RefusedCode == protocol.CloudErrLimitReached {
				if out.Row.State != protocol.CloudSandboxFailed {
					t.Errorf("refused row must be stored as failed, got %s", out.Row.State)
				}
				refusedWS.Add(1)
				return
			}
			if out.RefusedCode != "" {
				t.Errorf("unexpected refusedCode %q", out.RefusedCode)
				return
			}
			if out.Row.State != protocol.CloudSandboxCreating || out.Row.ServiceID != out.ServiceID {
				t.Errorf("admitted row must be creating with service_id persisted: %+v", out.Row)
			}
			switch out.ServiceID {
			case svcA:
				admittedA.Add(1)
			case svcB:
				admittedB.Add(1)
			}
			idMu.Lock()
			admittedIDs = append(admittedIDs, out.Row.ID)
			idMu.Unlock()
		}(i)
	}
	close(start)
	wg.Wait()

	if admittedA.Load() != 1 || admittedB.Load() != 1 || refusedWS.Load() != 2 {
		t.Fatalf("admit create counts: svcA=%d svcB=%d refused=%d (want 1, 1, 2)",
			admittedA.Load(), admittedB.Load(), refusedWS.Load())
	}

	// 2) ClaimNextCloudService on svcA's row while svcB is at MaxRunning=1 must NOT exceed svcB's cap.
	var rowA db.CloudSandboxRow
	for _, id := range admittedIDs {
		r, err := store.GetCloudSandbox(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if r.ServiceID == svcA {
			rowA = r
		}
	}
	if _, claimed, err := store.ClaimNextCloudService(ctx, rowA.ID, rowA.StateVersion, 0, []db.CloudServiceAdmission{cands[1]}); err != nil || claimed {
		t.Fatalf("ClaimNextCloudService onto full svcB: claimed=%v err=%v, want false, nil", claimed, err)
	}

	// 3) Pause both sandboxes on svcA (move rowB to svcA then pause both), then concurrently resume
	//    both under service MaxRunning=1 (workspace MaxRunning=5): only 1 may transition to resuming.
	var rowB db.CloudSandboxRow
	for _, id := range admittedIDs {
		if id != rowA.ID {
			var err error
			rowB, err = store.GetCloudSandbox(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	svcAPtr := svcA
	rowA, err = store.TransitionCloudSandbox(ctx, rowA.ID, rowA.StateVersion, protocol.CloudSandboxPaused, db.CloudSandboxPatch{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	rowB, err = store.TransitionCloudSandbox(ctx, rowB.ID, rowB.StateVersion, protocol.CloudSandboxPaused, db.CloudSandboxPatch{ServiceID: &svcAPtr}, nil)
	if err != nil {
		t.Fatal(err)
	}

	resStart := make(chan struct{})
	var resWG sync.WaitGroup
	var resOK, resRefused atomic.Int32
	for _, r := range []db.CloudSandboxRow{rowA, rowB} {
		resWG.Add(1)
		go func(sb db.CloudSandboxRow) {
			defer resWG.Done()
			<-resStart
			out, err := store.AdmitResumeCloudSandbox(ctx, sb.ID, sb.StateVersion, ws.ID, svcA, 5, 1,
				db.CloudEventRow{Type: protocol.CloudEventResuming})
			if err != nil {
				t.Errorf("AdmitResumeCloudSandbox(%s): %v", sb.ID, err)
				return
			}
			if out.RefusedCode == protocol.CloudErrLimitReached {
				if out.Row.State != protocol.CloudSandboxPaused {
					t.Errorf("refused resume must stay paused, got %s", out.Row.State)
				}
				resRefused.Add(1)
				return
			}
			if out.Row.State != protocol.CloudSandboxResuming {
				t.Errorf("admitted resume must be resuming, got %s", out.Row.State)
			}
			resOK.Add(1)
		}(r)
	}
	close(resStart)
	resWG.Wait()

	if resOK.Load() != 1 || resRefused.Load() != 1 {
		t.Fatalf("concurrent per-service resume: ok=%d refused=%d (want 1, 1)", resOK.Load(), resRefused.Load())
	}

	// 4) Stale state_version on AdmitResumeCloudSandbox returns ErrCloudStateConflict.
	if _, err := store.AdmitResumeCloudSandbox(ctx, rowA.ID, 0, ws.ID, svcA, 5, 5, db.CloudEventRow{}); !errors.Is(err, db.ErrCloudStateConflict) {
		t.Fatalf("expected ErrCloudStateConflict on stale version, got %v", err)
	}
}
