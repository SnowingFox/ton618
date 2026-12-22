package db

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

type fakeCloudSyncRows struct {
	rows   [][]any
	idx    int
	rowErr error
	closed bool
}

func (r *fakeCloudSyncRows) Next() bool {
	if r.idx >= len(r.rows) {
		return false
	}
	r.idx++
	return true
}

func (r *fakeCloudSyncRows) Scan(dest ...any) error {
	row := r.rows[r.idx-1]
	if len(dest) != len(row) {
		return fmt.Errorf("scan dest count %d != row len %d", len(dest), len(row))
	}
	for i := range dest {
		switch d := dest[i].(type) {
		case *string:
			*d = row[i].(string)
		case *[]byte:
			*d = row[i].([]byte)
		default:
			return fmt.Errorf("unsupported scan dest %T", dest[i])
		}
	}
	return nil
}

func (r *fakeCloudSyncRows) Err() error { return r.rowErr }
func (r *fakeCloudSyncRows) Close()     { r.closed = true }

type fakeCloudSyncQuerier struct {
	responses []*fakeCloudSyncRows
	callIdx   int
}

func (q *fakeCloudSyncQuerier) Query(_ context.Context, _ string, _ ...any) (cloudSyncRows, error) {
	if q.callIdx >= len(q.responses) {
		return nil, errors.New("unexpected extra query")
	}
	resp := q.responses[q.callIdx]
	q.callIdx++
	return resp, nil
}

// TestActiveCloudSyncSnapshotChecksRowsErrOnAllThreeQueries verifies TON-279:
// a mid-scan rows.Err() on ANY of the three queries (cloud_folder_copies, cloud_thread_sync,
// cloud_sync_uploads) must return an error rather than a partial active map that would cause
// CleanupExpiredCloudSync to mass-delete live cloud-sync blobs.
func TestActiveCloudSyncSnapshotChecksRowsErrOnAllThreeQueries(t *testing.T) {
	sentinel := errors.New("simulated TCP reset mid-scan")

	makeCleanResponses := func() []*fakeCloudSyncRows {
		return []*fakeCloudSyncRows{
			{rows: [][]any{{"cloud-sync/archives/folder-1"}}},
			{rows: [][]any{{"cloud-sync/handoffs/h-1", "cloud-sync/bases/b-1", "cloud-sync/changesets/c-1", "cloud-sync/workspaces/w-1"}}},
			{rows: [][]any{{"up-1", "uploading", "cloud-sync/uploads/up-1/final", []byte(`[{"index":0,"blobKey":"cloud-sync/uploads/up-1/part-00000"}]`)}}},
		}
	}

	// Baseline: all three queries succeed and return every active blob key + active upload prefix.
	qOK := &fakeCloudSyncQuerier{responses: makeCleanResponses()}
	snap, err := activeCloudSyncSnapshot(context.Background(), qOK)
	if err != nil {
		t.Fatalf("clean snapshot failed: %v", err)
	}
	for _, wantKey := range []string{
		"cloud-sync/archives/folder-1",
		"cloud-sync/handoffs/h-1",
		"cloud-sync/bases/b-1",
		"cloud-sync/changesets/c-1",
		"cloud-sync/workspaces/w-1",
		"cloud-sync/uploads/up-1/final",
		"cloud-sync/uploads/up-1/part-00000",
	} {
		if !snap.BlobKeys[wantKey] {
			t.Fatalf("missing active blob key %q in %+v", wantKey, snap.BlobKeys)
		}
	}
	if !snap.UploadPrefixes["cloud-sync/uploads/up-1/"] {
		t.Fatalf("missing active upload prefix in %+v", snap.UploadPrefixes)
	}

	// Inject mid-scan rows.Err() on each of the three queries independently.
	cases := []struct {
		name      string
		failIndex int
		wantSub   string
	}{
		{name: "query1_cloud_folder_copies", failIndex: 0, wantSub: "cloud_folder_copies"},
		{name: "query2_cloud_thread_sync", failIndex: 1, wantSub: "cloud_thread_sync"},
		{name: "query3_cloud_sync_uploads", failIndex: 2, wantSub: "cloud_sync_uploads"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resps := makeCleanResponses()
			resps[tc.failIndex].rowErr = sentinel
			q := &fakeCloudSyncQuerier{responses: resps}
			got, err := activeCloudSyncSnapshot(context.Background(), q)
			if !errors.Is(err, sentinel) {
				t.Fatalf("expected sentinel rows.Err() for %s, got err=%v snap=%+v", tc.name, err, got)
			}
			if !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("error %q missing table context %q", err.Error(), tc.wantSub)
			}
			if len(got.BlobKeys) != 0 || len(got.UploadPrefixes) != 0 {
				t.Fatalf("must not return partial snapshot on rows.Err(): %+v", got)
			}
			if !resps[tc.failIndex].closed {
				t.Fatalf("rows were not closed on rows.Err() for %s", tc.name)
			}
		})
	}
}
