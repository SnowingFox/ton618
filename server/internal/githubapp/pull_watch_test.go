package githubapp

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestWatchedPullsRequestAsksForAllInOne(t *testing.T) {
	body, err := WatchedPullsRequest("acme/api", []int{7, 12})
	if err != nil {
		t.Fatal(err)
	}
	q := body["query"].(string)
	for _, want := range []string{"p7: pullRequest(number: 7)", "p12: pullRequest(number: 12)"} {
		if !strings.Contains(q, want) {
			t.Errorf("no %q in %s", want, q)
		}
	}
	if _, err := WatchedPullsRequest("acme/api", make([]int, MaxWatchedPulls+1)); err == nil {
		t.Error("a request without a limit")
	}
	if _, err := WatchedPullsRequest("acme", []int{1}); err == nil {
		t.Error("a repository without an owner")
	}
}

func TestWatchedChecks(t *testing.T) {
	const ok, bad, runs = `{"name":"lint","status":"COMPLETED","conclusion":"SUCCESS"}`,
		`{"name":"test","status":"COMPLETED","conclusion":"FAILURE","detailsUrl":"https://github.com/r/1"}`, `{"name":"build","status":"IN_PROGRESS"}`
	const oldBad, oldRuns = `{"context":"ci/old","state":"ERROR","targetUrl":"https://ci/1"}`, `{"context":"ci/old","state":"PENDING"}`
	for _, tc := range []struct{ rollup, list, state, failed string }{
		{"SUCCESS", ok, "passing", ""},
		{"PENDING", ok + "," + runs, "pending", ""},
		{"PENDING", ok + "," + oldRuns, "pending", ""},
		{"PENDING", bad + "," + runs, "failing", "test"}, // said while others still run
		{"FAILURE", oldBad, "failing", "ci/old"},
		{"FAILURE", ok, "failing", ""}, // the one that failed is past the first hundred
		{"FAILURE", ok + `,{"name":"deploy","status":"COMPLETED","conclusion":"CANCELLED"}`, "none", ""},
		{"EXPECTED", "", "pending", ""},
		{"", "", "none", ""},
	} {
		roll := "null"
		if tc.rollup != "" {
			roll = fmt.Sprintf(`{"state":%q,"contexts":{"nodes":[%s]}}`, tc.rollup, tc.list)
		}
		got, err := ParseWatchedPulls(fmt.Appendf(nil, `{"data":{"repository":{"p7":{"number":7,"state":"OPEN","headRefOid":"abc","commits":{"nodes":[{"commit":{"oid":"abc","statusCheckRollup":%s}}]}}}}}`, roll))
		if err != nil {
			t.Fatal(err)
		}
		var failed []string
		for _, c := range got[7].FailedChecks {
			failed = append(failed, c.Name)
		}
		if got[7].ChecksState != tc.state || strings.Join(failed, ",") != tc.failed || got[7].State != "open" {
			t.Errorf("%s with %s: %+v, want %s and %q", tc.rollup, tc.list, got[7], tc.state, tc.failed)
		}
	}
}

func TestParseWatchedPullsWithoutAnAnswer(t *testing.T) {
	if _, err := ParseWatchedPulls([]byte(`{"data":{"repository":null},"errors":[{"type":"NOT_FOUND"}]}`)); !errors.Is(err, ErrNoPullsAnswer) {
		t.Errorf("hidden repository: %v", err)
	}
	if _, err := ParseWatchedPulls([]byte(`{"errors":[{"type":"RATE_LIMITED","message":"slow down"}]}`)); !IsLimited(err) {
		t.Errorf("limited: %v", err)
	}
	got, err := ParseWatchedPulls([]byte(`{"data":{"repository":{"p7":null,"p8":{"number":8,"state":"MERGED"}}},"errors":[{"type":"NOT_FOUND"}]}`))
	if err != nil || len(got) != 1 || got[8].State != "merged" {
		t.Errorf("one of two is missing: %v, %v", got, err)
	}
}
