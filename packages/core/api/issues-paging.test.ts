import assert from "node:assert/strict";
import { describe, it as test } from "node:test";
import type { Issue } from "../protocol/issues";
import { ISSUE_LIST_PAGE_SIZE, listAllIssuesReq, type IssueRequestFn } from "./issues";

/*
 * TON-338 L2: the thread panel's Issues tab needs every matching issue (group counts, paging and
 * search), not the first 250. The client reads the paged list (`paged=true`) until the server
 * stops returning `nextOffset`, which it sets while the database page was full, so rows trimmed by
 * access filtering never end the read early.
 */

const issue = (n: number): Issue => ({
  id: `iss-${n}`,
  code: `TON-${n}`,
  number: n,
  title: `Issue ${n}`,
  status: "todo",
  priority: "normal",
  createdAt: "2026-12-10T10:00:00Z",
  updatedAt: "2026-12-10T10:00:00Z",
});

function scriptedServer(total: number, opts: { hidePerPage?: number } = {}) {
  const calls: Record<string, unknown>[] = [];
  const req = (async (path: string, options?: { query?: Record<string, unknown> }) => {
    assert.equal(path, "/api/issues");
    const query = options?.query ?? {};
    calls.push(query);
    const offset = Number(query.offset ?? 0);
    const limit = Number(query.limit);
    const rows = Array.from({ length: Math.max(0, Math.min(limit, total - offset)) }, (_, i) => issue(offset + i + 1));
    const full = rows.length === limit;
    // Access filtering drops rows after the database page was read.
    const visible = opts.hidePerPage ? rows.slice(opts.hidePerPage) : rows;
    return { issues: visible, ...(full ? { nextOffset: offset + limit } : {}) };
  }) as IssueRequestFn;
  return { req, calls };
}

describe("listAllIssuesReq (paged issue list)", () => {
  test("reads every page until the server stops returning nextOffset", async () => {
    const { req, calls } = scriptedServer(1203);
    const got = await listAllIssuesReq(req, { captainId: "cap-1" });
    assert.equal(got.issues.length, 1203);
    assert.equal(got.issues.at(-1)?.code, "TON-1203");
    assert.equal(got.truncated, false);
    assert.deepEqual(calls.map((c) => c.offset ?? 0), [0, 500, 1000]);
    for (const c of calls) {
      assert.equal(c.paged, true);
      assert.equal(c.limit, ISSUE_LIST_PAGE_SIZE);
      assert.equal(c.captainId, "cap-1");
    }
  });

  test("keeps reading when access filtering trimmed a full page", async () => {
    const { req, calls } = scriptedServer(1100, { hidePerPage: 3 });
    const got = await listAllIssuesReq(req, { projectId: "p" });
    assert.equal(calls.length, 3);
    assert.equal(got.issues.length, 1100 - 9);
    assert.equal(got.truncated, false);
  });

  test("stops at the cap and reports that more issues exist", async () => {
    const { req, calls } = scriptedServer(1203);
    const got = await listAllIssuesReq(req, { captainId: "cap-1" }, { max: 1000 });
    assert.equal(got.issues.length, 1000);
    assert.equal(got.truncated, true);
    assert.equal(calls.length, 2);
  });

  test("forwards the search term so a server-side search covers every issue", async () => {
    const { req, calls } = scriptedServer(3);
    await listAllIssuesReq(req, { captainId: "cap-1", q: "TON-2" });
    assert.equal(calls[0]?.q, "TON-2");
  });
});
