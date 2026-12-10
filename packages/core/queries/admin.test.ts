import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { QueryClient } from "@tanstack/react-query";
import { isAdminPrincipal, ledgerCursor, nextPageCursor, runCursor, timeCursor } from "./admin";
import { applyWorkspaceEventToQueryClient, queryKeys } from "./keys";

describe("admin cursors", () => {
  it("next page cursor is the last row's cursor on a full page", () => {
    const rows = [{ id: 30 }, { id: 29 }, { id: 28 }];
    assert.equal(nextPageCursor(rows, 3, ledgerCursor), "28");
  });

  it("a short page means there is nothing older", () => {
    assert.equal(nextPageCursor([{ id: 5 }], 3, ledgerCursor), undefined);
    assert.equal(nextPageCursor([], 3, ledgerCursor), undefined);
  });

  it("telemetry rows page by time, runs by start", () => {
    assert.equal(timeCursor({ time: "2026-12-10T12:00:00Z" }), "2026-12-10T12:00:00Z");
    assert.equal(runCursor({ startedAt: "2026-12-10T11:00:00Z" }), "2026-12-10T11:00:00Z");
  });
});

describe("admin gating", () => {
  it("local owner and owner/admin roles see the admin area", () => {
    assert.equal(isAdminPrincipal({ kind: "local_owner", workspaceId: "w" }), true);
    assert.equal(isAdminPrincipal({ kind: "user", workspaceId: "w", role: "admin" }), true);
    assert.equal(isAdminPrincipal({ kind: "user", workspaceId: "w", role: "owner" }), true);
  });

  it("members, machines and unknown callers don't", () => {
    assert.equal(isAdminPrincipal({ kind: "user", workspaceId: "w", role: "member" }), false);
    assert.equal(isAdminPrincipal({ kind: "node", workspaceId: "w" }), false);
    assert.equal(isAdminPrincipal(undefined), false);
  });
});

describe("billing.updated", () => {
  it("invalidates every billing query and nothing else", () => {
    const client = new QueryClient();
    client.setQueryData(queryKeys.billing.account(), { balanceMicros: 1 });
    client.setQueryData(queryKeys.billing.ledger(50), { pages: [], pageParams: [] });
    client.setQueryData(queryKeys.billing.usage({ groupBy: "day" }), { buckets: [] });
    client.setQueryData(queryKeys.admin.overview("24h"), { range: "24h" });

    applyWorkspaceEventToQueryClient(client, { type: "billing.updated" });

    const stale = (key: readonly unknown[]) => client.getQueryState(key)?.isInvalidated;
    assert.equal(stale(queryKeys.billing.account()), true);
    assert.equal(stale(queryKeys.billing.ledger(50)), true);
    assert.equal(stale(queryKeys.billing.usage({ groupBy: "day" })), true);
    assert.equal(stale(queryKeys.admin.overview("24h")), false);
    client.clear();
  });
});
