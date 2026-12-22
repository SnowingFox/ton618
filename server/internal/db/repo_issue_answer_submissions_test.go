package db_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestIssueAnswerSubmissionHasOneOwner(t *testing.T) {
	store := openIssuesTestStore(t)
	ctx := context.Background()
	key, now := uuid.NewString(), time.Now()
	claim := func(at time.Time) (bool, string) {
		t.Helper()
		owner, results, err := store.ClaimIssueAnswerSubmission(ctx, key, at, time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		return owner, string(results)
	}
	if owner, _ := claim(now); !owner {
		t.Fatal("the first copy owns the submission")
	}
	if owner, results := claim(now.Add(time.Second)); owner || results != "" {
		t.Fatalf("a second copy waits: owner %v, results %q", owner, results)
	}
	// Its server went away: a later copy takes over, once.
	if owner, _ := claim(now.Add(2 * time.Minute)); !owner {
		t.Fatal("an abandoned submission has a new owner")
	}
	if owner, _ := claim(now.Add(2 * time.Minute)); owner {
		t.Fatal("two copies took over")
	}
	if asks, err := store.FinishIssueAnswerSubmission(ctx, key, []byte(`["sent"]`)); err != nil || len(asks) != 0 {
		t.Fatal(asks, err)
	}
	if asks, err := store.FinishIssueAnswerSubmission(ctx, key, []byte(`["again"]`)); err != nil || asks != nil {
		t.Fatalf("a done submission is finished once: %v %v", asks, err)
	}
	if owner, results := claim(now.Add(time.Hour)); owner || results != `["sent"]` {
		t.Fatalf("a finished submission gives its results: owner %v, results %q", owner, results)
	}
	// After a day it is forgotten when the next one starts.
	if owner, _, err := store.ClaimIssueAnswerSubmission(ctx, uuid.NewString(), now.Add(25*time.Hour), time.Minute); err != nil || !owner {
		t.Fatal(owner, err)
	}
	if owner, _ := claim(now.Add(25 * time.Hour)); !owner {
		t.Fatal("an old submission is still kept")
	}
}
