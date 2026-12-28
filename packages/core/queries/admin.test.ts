import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { QueryClient } from "@tanstack/react-query";
import {
  canOpenAdmin,
  isAdminPrincipal,
  isOperatorPrincipal,
  ledgerCursor,
  nextPageCursor,
  runCursor,
  timeCursor,
} from "./admin";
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

  it("canOpenAdmin hides /admin from 1-person personal non-operators and regular members", () => {
    // 1-person personal workspace owner (non-operator) -> hidden
    assert.equal(
      canOpenAdmin({ kind: "user", workspaceId: "w", role: "owner", operator: false, workspaceKind: "personal", workspaceMemberCount: 1 }),
      false,
    );
    // Regular team member -> hidden
    assert.equal(
      canOpenAdmin({ kind: "user", workspaceId: "w", role: "member", operator: false, workspaceKind: "team", workspaceMemberCount: 5 }),
      false,
    );
    // Team workspace admin / owner (non-operator) -> visible, not operator
    assert.equal(
      canOpenAdmin({ kind: "user", workspaceId: "w", role: "admin", operator: false, workspaceKind: "team", workspaceMemberCount: 3 }),
      true,
    );
    assert.equal(
      isOperatorPrincipal({ kind: "user", workspaceId: "w", role: "admin", operator: false, workspaceKind: "team", workspaceMemberCount: 3 }),
      false,
    );
    // Multi-member personal workspace owner -> visible
    assert.equal(
      canOpenAdmin({ kind: "user", workspaceId: "w", role: "owner", operator: false, workspaceKind: "personal", workspaceMemberCount: 2 }),
      true,
    );
    // Server operator even in a 1-person personal workspace -> visible and operator
    assert.equal(
      canOpenAdmin({ kind: "user", workspaceId: "w", role: "owner", operator: true, workspaceKind: "personal", workspaceMemberCount: 1 }),
      true,
    );
    assert.equal(
      isOperatorPrincipal({ kind: "user", workspaceId: "w", role: "owner", operator: true, workspaceKind: "personal", workspaceMemberCount: 1 }),
      true,
    );
    // Local owner -> visible and operator
    assert.equal(canOpenAdmin({ kind: "local_owner", workspaceId: "w" }), true);
    assert.equal(isOperatorPrincipal({ kind: "local_owner", workspaceId: "w" }), true);
    assert.equal(canOpenAdmin(undefined), false);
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

describe("workspace config gating (TON-126)", () => {
  // Imported lazily so this file keeps working without React in scope.
  it("owners, admins and the local owner change shared config; members don't", async () => {
    const { canChangeWorkspaceConfig, activeWorkspaceRole } = await import("./github");
    const me = (role: "owner" | "admin" | "member", activeRole?: "owner" | "admin" | "member") => ({
      kind: "user" as const,
      workspaceId: "team",
      activeWorkspaceId: "team",
      role,
      signedIn: true,
      workspaces: activeRole
        ? [
            { id: "mine", name: "Mine", slug: "mine", role: "owner" as const, allowPrivateThreads: true, createdAt: "", updatedAt: "" },
            { id: "team", name: "Team", slug: "team", role: activeRole, allowPrivateThreads: true, createdAt: "", updatedAt: "" },
          ]
        : undefined,
    });
    assert.equal(canChangeWorkspaceConfig({ kind: "local_owner", workspaceId: "w", signedIn: true }), true);
    assert.equal(canChangeWorkspaceConfig(me("owner")), true);
    assert.equal(canChangeWorkspaceConfig(me("admin")), true);
    assert.equal(canChangeWorkspaceConfig(me("member")), false);
    // The active workspace's membership wins over the principal's role.
    assert.equal(canChangeWorkspaceConfig(me("owner", "member")), false);
    assert.equal(activeWorkspaceRole(me("member", "admin")), "admin");
    // Still loading: never enabled first and disabled later.
    assert.equal(canChangeWorkspaceConfig(undefined), false);
  });
});
