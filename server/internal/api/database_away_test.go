package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/kv"
	"github.com/SnowingFox/ton618/server/internal/testdb"
)

// While only the database is away a message is refused with the reason, whichever part of the server notices
// first, and never as if the thread or the workspace did not exist.
func TestAMessageIsRefusedWithTheReasonWhileTheDatabaseIsAway(t *testing.T) {
	f := newSharingFixture(t)
	way := testdb.NewCuttable(t, testdb.DSN(t))
	store, err := db.Open(f.ctx, way.DSN)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	th := f.thread("workspace", true)
	whole := f.srv
	signIn := auth.NewService(store, kv.NewMemory(), whole.cfg, auth.Options{})
	signIn.SetSessionStore(store)
	for name, deps := range map[string]Dependencies{
		"the sign-in works":  {Config: whole.cfg, DB: store, Auth: f.authn, NodeHub: whole.nodeHub},
		"the sign-in is out": {Config: whole.cfg, DB: store, Auth: signIn, NodeHub: whole.nodeHub},
	} {
		way.Back()
		f.router = NewServer(deps).Router()
		for _, ref := range []string{th.ID, th.Code} {
			if rec := f.do(f.creatorTok, f.teamWS.ID, http.MethodGet, "/api/threads/"+ref, nil); rec.Code != http.StatusOK {
				t.Fatalf("%s: read before: %d %s", name, rec.Code, rec.Body)
			}
		}
		way.Cut()
		for _, ref := range []string{th.ID, th.Code} {
			rec := f.do(f.creatorTok, f.teamWS.ID, http.MethodPost, "/api/threads/"+ref+"/turns", map[string]any{"message": "hello"})
			var got struct{ Code, Message string }
			_ = json.Unmarshal(rec.Body.Bytes(), &got)
			if rec.Code != http.StatusServiceUnavailable || got.Code != errCodeDatabaseAway || got.Message != databaseAwayMessage {
				t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
			}
		}
	}
}
