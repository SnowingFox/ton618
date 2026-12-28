import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { QueryClient } from "@tanstack/react-query";
import { Ton618ApiError } from "../api/client-transport";
import {
  canOpenAdmin,
  dropRefusedAdmin,
  handleAdminAccessRefusal,
  isAdminPrincipal,
  isOperatorPrincipal,
  ledgerCursor,
  nextPageCursor,
  runCursor,
  syncActiveWorkspaceRoleToAdminState,
  timeCursor,
} from "./admin";
import { applyWorkspaceEventToQueryClient, queryKeys } from "./keys";
import { useWorkspaceStore } from "../stores/workspace-store";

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

describe("admin permission revocation and cache clearing", () => {
  it("demotion in the same workspace closes whoami and wipes all cached admin reports", () => {
    const client = new QueryClient();
    useWorkspaceStore.getState().setActiveWorkspaceId("ws-team");
    client.setQueryData(queryKeys.auth.whoami(), {
      kind: "user",
      userId: "u-1",
      workspaceId: "ws-team",
      role: "admin",
      operator: false,
      workspaceKind: "team",
      workspaceMemberCount: 5,
    });
    const key30 = queryKeys.admin.usageOverview({ range: "30d", scope: "workspace", tz: "UTC" });
    const key7 = queryKeys.admin.usageOverview({ range: "7d", scope: "workspace", tz: "UTC" });
    client.setQueryData(key30, { scope: "workspace", range: "30d", people: [{ name: "Ben" }] });
    client.setQueryData(key7, { scope: "workspace", range: "7d", people: [{ name: "Ben" }] });

    syncActiveWorkspaceRoleToAdminState(
      {
        kind: "user",
        userId: "u-1",
        workspaceId: "ws-team",
        activeWorkspaceId: "ws-team",
        role: "member",
        signedIn: true,
        workspaces: [{ id: "ws-team", name: "Team", slug: "team", kind: "team", role: "member", allowPrivateThreads: true, createdAt: "", updatedAt: "" }],
      },
      client,
    );

    const updatedWho = client.getQueryData<Parameters<typeof canOpenAdmin>[0]>(queryKeys.auth.whoami());
    assert.equal(canOpenAdmin(updatedWho), false);
    assert.equal(client.getQueryData(key30), undefined);
    assert.equal(client.getQueryData(key7), undefined);
    assert.equal(client.getQueryState(queryKeys.auth.whoami())?.isInvalidated, true);
    client.clear();
  });

  it("unchanged admin role keeps cached admin reports intact", () => {
    const client = new QueryClient();
    useWorkspaceStore.getState().setActiveWorkspaceId("ws-team");
    client.setQueryData(queryKeys.auth.whoami(), {
      kind: "user",
      userId: "u-1",
      workspaceId: "ws-team",
      role: "admin",
      operator: false,
      workspaceKind: "team",
      workspaceMemberCount: 5,
    });
    const key30 = queryKeys.admin.usageOverview({ range: "30d", scope: "workspace", tz: "UTC" });
    client.setQueryData(key30, { scope: "workspace", range: "30d", people: [{ name: "Ben" }] });

    syncActiveWorkspaceRoleToAdminState(
      {
        kind: "user",
        userId: "u-1",
        workspaceId: "ws-team",
        activeWorkspaceId: "ws-team",
        role: "admin",
        signedIn: true,
        workspaces: [{ id: "ws-team", name: "Team", slug: "team", kind: "team", role: "admin", allowPrivateThreads: true, createdAt: "", updatedAt: "" }],
      },
      client,
    );

    assert.ok(client.getQueryData(key30));
    assert.equal(client.getQueryState(queryKeys.auth.whoami())?.isInvalidated, false);
    client.clear();
  });

  it("403 refusal clears all admin ranges and scopes, while 403 operator_only keeps workspace access and 503 changes nothing", () => {
    const client = new QueryClient();
    const keyAll = queryKeys.admin.usageOverview({ range: "30d", scope: "all", tz: "UTC" });
    const keyWs = queryKeys.admin.usageOverview({ range: "30d", scope: "workspace", tz: "UTC" });
    client.setQueryData(queryKeys.auth.whoami(), {
      kind: "user",
      userId: "u-1",
      workspaceId: "ws-team",
      role: "admin",
      operator: true,
      workspaceKind: "team",
      workspaceMemberCount: 5,
    });
    client.setQueryData(keyAll, { scope: "all", people: [{ name: "Clara" }] });
    client.setQueryData(keyWs, { scope: "workspace", people: [{ name: "Ben" }] });

    // Transient 503 must not revoke permissions or clear cached data.
    assert.equal(handleAdminAccessRefusal(client, new Ton618ApiError("unavailable", { status: 503, code: "server_error" })), "none");
    assert.equal(isOperatorPrincipal(client.getQueryData(queryKeys.auth.whoami())), true);
    assert.ok(client.getQueryData(keyAll));

    // 403 operator_only clears scope=all but preserves workspace admin access and workspace report.
    assert.equal(handleAdminAccessRefusal(client, new Ton618ApiError("operator only", { status: 403, code: "operator_only" })), "operator_revoked");
    assert.equal(isOperatorPrincipal(client.getQueryData(queryKeys.auth.whoami())), false);
    assert.equal(canOpenAdmin(client.getQueryData(queryKeys.auth.whoami())), true);
    assert.equal(client.getQueryData(keyAll), undefined);
    assert.ok(client.getQueryData(keyWs));

    // Generic 403 clears all admin reports and closes the gate.
    assert.equal(handleAdminAccessRefusal(client, new Ton618ApiError("forbidden", { status: 403, code: "forbidden" })), "admin_revoked");
    assert.equal(canOpenAdmin(client.getQueryData(queryKeys.auth.whoami())), false);
    assert.equal(client.getQueryData(keyWs), undefined);
    client.clear();
  });

  it("dropRefusedAdmin handles cross-page admin/operator refusals and ignores unrelated resource refusals", () => {
    const client = new QueryClient();
    const keyAll = queryKeys.admin.usageOverview({ range: "30d", scope: "all", tz: "UTC" });
    const keyWs = queryKeys.admin.usageOverview({ range: "30d", scope: "workspace", tz: "UTC" });
    const keyTurnHold = queryKeys.admin.turnHold();
    const keyCloudAdmin = queryKeys.cloud.admin();
    const keyCloudKept = queryKeys.cloud.kept();
    const keyRuns = queryKeys.admin.runs({ limit: 50 });
    const keyThread = queryKeys.threads.detail("th-1");
    client.setQueryData(queryKeys.auth.whoami(), {
      kind: "user",
      userId: "u-1",
      workspaceId: "ws-team",
      role: "admin",
      operator: true,
      workspaceKind: "team",
      workspaceMemberCount: 5,
    });
    client.setQueryData(keyAll, { scope: "all", people: [{ name: "Clara" }] });
    client.setQueryData(keyWs, { scope: "workspace", people: [{ name: "Ben" }] });
    client.setQueryData(keyTurnHold, { active: false });
    client.setQueryData(keyCloudAdmin, { providers: [] });
    client.setQueryData(keyCloudKept, { cantPause: [], cantSave: [], leftovers: [] });
    client.setQueryData(keyRuns, { pages: [[]], pageParams: [undefined] });
    client.setQueryData(keyThread, { id: "th-1" });

    // Unrelated thread 403 does not revoke Admin permissions.
    const threadQuery = client.getQueryCache().find({ queryKey: keyThread })!;
    assert.equal(
      dropRefusedAdmin(client, new Ton618ApiError("forbidden", { status: 403, code: "forbidden" }), threadQuery),
      "none",
    );
    assert.equal(isOperatorPrincipal(client.getQueryData(queryKeys.auth.whoami())), true);
    assert.ok(client.getQueryData(keyAll));

    // operator_only on Cloud kept (/api/admin/cloud/kept) drops all operator caches including scope=all, turn-hold, cloud admin & kept, preserving workspace report.
    const keptQuery = client.getQueryCache().find({ queryKey: keyCloudKept })!;
    assert.equal(
      dropRefusedAdmin(client, new Ton618ApiError("operator only", { status: 403, code: "operator_only" }), keptQuery),
      "operator_revoked",
    );
    assert.equal(isOperatorPrincipal(client.getQueryData(queryKeys.auth.whoami())), false);
    assert.equal(canOpenAdmin(client.getQueryData(queryKeys.auth.whoami())), true);
    assert.equal(client.getQueryData(keyAll), undefined);
    assert.equal(client.getQueryData(keyTurnHold), undefined);
    assert.equal(client.getQueryData(keyCloudAdmin), undefined);
    assert.equal(client.getQueryData(keyCloudKept), undefined);
    assert.ok(client.getQueryData(keyWs));

    // 403 on Executions (runs) closes Admin gate and wipes workspace Overview report.
    const runsQuery = client.getQueryCache().find({ queryKey: keyRuns })!;
    assert.equal(
      dropRefusedAdmin(client, new Ton618ApiError("forbidden", { status: 403, code: "forbidden" }), runsQuery),
      "admin_revoked",
    );
    assert.equal(canOpenAdmin(client.getQueryData(queryKeys.auth.whoami())), false);
    assert.equal(client.getQueryData(keyWs), undefined);
    client.clear();
  });

  it("routine auth/me refresh with unset operator=false does not demote an unchanged operator", () => {
    const client = new QueryClient();
    useWorkspaceStore.getState().setActiveWorkspaceId("ws-solo");
    client.setQueryData(queryKeys.auth.whoami(), {
      kind: "user",
      userId: "u-op",
      workspaceId: "ws-solo",
      role: "owner",
      operator: true,
      workspaceKind: "personal",
      workspaceMemberCount: 1,
    });
    const keyAll = queryKeys.admin.usageOverview({ range: "7d", scope: "all", tz: "UTC" });
    client.setQueryData(keyAll, { scope: "all", range: "7d", people: [{ name: "Clara" }] });

    // Production /api/auth/me embeds WhoAmI with zero-valued operator: false.
    syncActiveWorkspaceRoleToAdminState(
      {
        kind: "user",
        userId: "u-op",
        workspaceId: "ws-solo",
        activeWorkspaceId: "ws-solo",
        role: "owner",
        operator: false,
        signedIn: true,
        workspaces: [{ id: "ws-solo", name: "Personal", slug: "personal", kind: "personal", role: "owner", allowPrivateThreads: true, createdAt: "", updatedAt: "" }],
      },
      client,
    );

    const who = client.getQueryData<Parameters<typeof canOpenAdmin>[0]>(queryKeys.auth.whoami());
    assert.equal(isOperatorPrincipal(who), true);
    assert.equal(canOpenAdmin(who), true);
    assert.ok(client.getQueryData(keyAll));
    assert.equal(client.getQueryState(queryKeys.auth.whoami())?.isInvalidated, false);
    client.clear();
  });
});
