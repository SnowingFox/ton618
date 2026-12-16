package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TestThreadUnreadIsPersonal (TON-170): "Mark as unread" belongs to the person who set it.
// Anyone who can see the thread may mark it for themselves (viewers too); others never see the
// mark; people who cannot see the thread get 404; "read" clears only the caller's mark.
func TestThreadUnreadIsPersonal(t *testing.T) {
	f := newSharingFixture(t)
	th := f.thread("workspace", false)
	ws := f.teamWS.ID

	unreadIn := func(tok string) (list bool, detail bool) {
		t.Helper()
		rec := f.do(tok, ws, "GET", "/api/threads?limit=50", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("list: %d %s", rec.Code, rec.Body.String())
		}
		var threads []protocol.Thread
		_ = json.Unmarshal(rec.Body.Bytes(), &threads)
		for _, x := range threads {
			if x.ID == th.ID {
				list = x.Unread
			}
		}
		rec = f.do(tok, ws, "GET", "/api/threads/"+th.ID, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("detail: %d %s", rec.Code, rec.Body.String())
		}
		var d struct {
			Thread protocol.Thread `json:"thread"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &d)
		return list, d.Thread.Unread
	}

	if rec := f.do(f.viewerTok, ws, "POST", "/api/threads/"+th.ID+"/unread", nil); rec.Code != http.StatusOK {
		t.Fatalf("viewer mark unread: %d %s", rec.Code, rec.Body.String())
	}
	if l, d := unreadIn(f.viewerTok); !l || !d {
		t.Fatalf("viewer should see own unread mark, list=%v detail=%v", l, d)
	}
	// Reading the detail does not clear it (the client clears it on open).
	if l, _ := unreadIn(f.viewerTok); !l {
		t.Fatalf("a detail read must not clear the mark")
	}
	if l, d := unreadIn(f.creatorTok); l || d {
		t.Fatalf("creator must not see the viewer's mark, list=%v detail=%v", l, d)
	}
	if rec := f.do(f.outsideTok, f.otherWS.ID, "POST", "/api/threads/"+th.ID+"/unread", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("outsider: want 404, got %d", rec.Code)
	}
	if rec := f.do(f.creatorTok, ws, "POST", "/api/threads/"+th.ID+"/read", nil); rec.Code != http.StatusOK {
		t.Fatalf("creator mark read: %d", rec.Code)
	}
	if l, _ := unreadIn(f.viewerTok); !l {
		t.Fatalf("the creator's read must not clear the viewer's mark")
	}
	if rec := f.do(f.viewerTok, ws, "POST", "/api/threads/"+th.ID+"/read", nil); rec.Code != http.StatusOK {
		t.Fatalf("viewer mark read: %d", rec.Code)
	}
	if l, d := unreadIn(f.viewerTok); l || d {
		t.Fatalf("viewer mark should be cleared, list=%v detail=%v", l, d)
	}
}
