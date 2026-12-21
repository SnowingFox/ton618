package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/testdb"
)

// sqlCounter counts SQL statements and thread lookups (statements that read FROM threads).
type sqlCounter struct {
	mu            sync.Mutex
	statements    int
	threadLookups int
}

func (c *sqlCounter) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	c.mu.Lock()
	c.statements++
	if strings.Contains(data.SQL, "FROM threads WHERE id = $1") || strings.Contains(data.SQL, "FROM threads WHERE id = ANY($1)") {
		c.threadLookups++
	}
	c.mu.Unlock()
	return ctx
}

func (*sqlCounter) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

func (c *sqlCounter) reset() (int, int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	s, l := c.statements, c.threadLookups
	c.statements, c.threadLookups = 0, 0
	return s, l
}

// TestIssuePanelCostOn5001OpenIssues (TON-338 v2) measures what the thread panel costs on a
// captain with 5,001 open issues: the badge is one count request, the tab one groups request,
// "Show more" one group page, each with a bounded number of SQL statements and one thread lookup
// per request (batched access checks). Set TON338_COST_REPORT=<file> to write the numbers.
func TestIssuePanelCostOn5001OpenIssues(t *testing.T) {
	counter := &sqlCounter{}
	ctx := context.Background()
	dsn := testdb.DSN(t)
	setup := openAPITestDB(t)
	_ = setup
	store, err := db.OpenTraced(ctx, dsn, counter)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)

	captain, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, Title: "Cost captain " + randomHex(3),
		Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle, IsCaptain: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM issues WHERE captain_id = $1`, captain.ID)
		_ = store.DeleteThread(context.Background(), captain.ID)
	})
	desc := strings.Repeat("d", 240)
	if _, err := store.Pool().Exec(ctx, `
		INSERT INTO issues (id, workspace_id, captain_id, code, number, title, description, status, priority, labels, created_at, updated_at)
		SELECT gen_random_uuid()::text, $1, $2, 'CST' || $3 || '-' || g, 100000 + g, 'Synthetic issue ' || g, $4,
		       (ARRAY['todo','in_progress','in_review','needs_you'])[1 + (g % 4)], 'normal', '[]'::jsonb,
		       now() - (g || ' seconds')::interval, now()
		FROM generate_series(1, 5001) g`, db.DefaultWorkspaceID, captain.ID, randomHex(2), desc); err != nil {
		t.Fatal(err)
	}

	router := NewServer(Dependencies{Config: config.Load(), DB: store}).Router()
	type cost struct {
		Name                                       string
		Requests, Bytes, Statements, ThreadLookups int
		Rows                                       int
		Elapsed                                    time.Duration
	}
	var costs []cost
	measure := func(name string, paths ...string) []*httptest.ResponseRecorder {
		t.Helper()
		counter.reset()
		start := time.Now()
		c := cost{Name: name, Requests: len(paths)}
		var recs []*httptest.ResponseRecorder
		for _, path := range paths {
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
			if rec.Code != http.StatusOK {
				t.Fatalf("GET %s: %d %s", path, rec.Code, rec.Body.String())
			}
			c.Bytes += rec.Body.Len()
			c.Rows += strings.Count(rec.Body.String(), `"code":"CST`)
			recs = append(recs, rec)
		}
		c.Elapsed = time.Since(start)
		c.Statements, c.ThreadLookups = counter.reset()
		costs = append(costs, c)
		return recs
	}

	base := "captainId=" + captain.ID
	measure("Legacy default list (unchanged)", "/api/issues?"+base)
	badge := measure("Open badge (counts)", "/api/issues/counts?"+base+"&status=open")
	tab := measure("Issues tab (groups, first 30 per group)", "/api/issues/groups?"+base+"&roots=true")
	var cursorOf struct {
		Groups []struct {
			Status     string `json:"status"`
			NextCursor string `json:"nextCursor"`
		} `json:"groups"`
	}
	_ = json.Unmarshal(tab[0].Body.Bytes(), &cursorOf)
	todoCursor := ""
	for _, grp := range cursorOf.Groups {
		if grp.Status == "todo" {
			todoCursor = grp.NextCursor
		}
	}
	if todoCursor == "" {
		t.Fatal("todo window has no cursor")
	}
	measure("Show more (next 30 of one group, by cursor)", "/api/issues?paged=true&"+base+"&roots=true&group=todo&limit=30&after="+url.QueryEscape(todoCursor))
	measure("Search (server-side, groups)", "/api/issues/groups?"+base+"&roots=true&search=Synthetic%20issue%205001")

	var c struct {
		Total int `json:"total"`
	}
	_ = json.Unmarshal(badge[0].Body.Bytes(), &c)
	if c.Total != 5001 {
		t.Fatalf("badge total = %d, want 5001", c.Total)
	}
	var g struct {
		Total  int `json:"total"`
		Groups []struct {
			Count  int               `json:"count"`
			Issues []json.RawMessage `json:"issues"`
		} `json:"groups"`
	}
	_ = json.Unmarshal(tab[0].Body.Bytes(), &g)
	if g.Total != 5001 || len(g.Groups) != 4 {
		t.Fatalf("groups = total %d, %d groups", g.Total, len(g.Groups))
	}
	for _, grp := range g.Groups {
		if len(grp.Issues) != 30 {
			t.Fatalf("group window = %d rows, want 30", len(grp.Issues))
		}
	}

	var report strings.Builder
	report.WriteString("| Read | HTTP requests | Rows | Response bytes | SQL statements | Thread lookups | Elapsed |\n| --- | ---: | ---: | ---: | ---: | ---: | ---: |\n")
	for _, c := range costs {
		fmt.Fprintf(&report, "| %s | %d | %d | %d | %d | %d | %d ms |\n", c.Name, c.Requests, c.Rows, c.Bytes, c.Statements, c.ThreadLookups, c.Elapsed.Milliseconds())
		if c.Name != "Legacy default list (unchanged)" && (c.ThreadLookups > 2 || c.Statements > 20 || c.Requests != 1) {
			t.Errorf("%s: %d requests, %d statements, %d thread lookups (want 1 request, bounded SQL, batched lookups)", c.Name, c.Requests, c.Statements, c.ThreadLookups)
		}
	}
	t.Log("\n" + report.String())
	if out := os.Getenv("TON338_COST_REPORT"); out != "" {
		_ = os.WriteFile(out, []byte(report.String()), 0o644)
	}
}
