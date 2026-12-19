import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { GalaxiaApiClient } from "./client";

type Call = { method: string; path: string; query: string; body?: unknown };

/** A client whose fetch records each call and answers with `respond(call)`. */
const recordingClient = (respond: (call: Call) => unknown = () => ({})) => {
  const calls: Call[] = [];
  const client = new GalaxiaApiClient({
    baseUrl: "http://ton.test/",
    fetch: (async (input: string | URL | Request, init?: RequestInit) => {
      const url = new URL(typeof input === "string" ? input : input.toString());
      const call: Call = {
        method: init?.method ?? "GET",
        path: url.pathname,
        query: url.search,
        body: typeof init?.body === "string" ? JSON.parse(init.body) : undefined,
      };
      calls.push(call);
      const payload = respond(call);
      return payload === undefined
        ? new Response(null, { status: 204 })
        : new Response(JSON.stringify(payload), { status: 200 });
    }) as typeof fetch,
  });
  return { client, calls };
};

describe("machines-round client routes", () => {
  it("each method hits the PLAN route with the right method, query and body", async () => {
    const { client, calls } = recordingClient(() => ({}));
    const cases: Array<[() => Promise<unknown>, Call]> = [
      [() => client.getMachinesConfig(), { method: "GET", path: "/api/machines/config", query: "" }],
      [() => client.listMachines({ projectId: "p1" }), { method: "GET", path: "/api/machines", query: "?projectId=p1" }],
      [() => client.createMachine({ name: "a", start: false }), { method: "POST", path: "/api/machines", query: "", body: { name: "a", start: false } }],
      [() => client.getMachine("m/1"), { method: "GET", path: "/api/machines/m%2F1", query: "" }],
      [() => client.deleteMachine("m1"), { method: "DELETE", path: "/api/machines/m1", query: "" }],
      [() => client.wakeMachine("m1"), { method: "POST", path: "/api/machines/m1/wake", query: "" }],
      [() => client.sleepMachine("m1"), { method: "POST", path: "/api/machines/m1/sleep", query: "" }],
      [() => client.keepMachineAwake("m1", 2), { method: "POST", path: "/api/machines/m1/keep-awake", query: "", body: { hours: 2 } }],
      [() => client.keepMachineAwake("m1"), { method: "POST", path: "/api/machines/m1/keep-awake", query: "", body: {} }],
      [() => client.cancelKeepAwake("m1"), { method: "DELETE", path: "/api/machines/m1/keep-awake", query: "" }],
      [() => client.checkpointMachine("m1"), { method: "POST", path: "/api/machines/m1/checkpoint", query: "" }],
      [() => client.restoreMachine("m1", "c1"), { method: "POST", path: "/api/machines/m1/restore", query: "", body: { checkpointId: "c1" } }],
      [() => client.listMachineEvents("m1", 5), { method: "GET", path: "/api/machines/m1/events", query: "?limit=5" }],
      [() => client.listDevices(), { method: "GET", path: "/api/devices", query: "" }],
      [() => client.listDevicePairings(), { method: "GET", path: "/api/devices/pairings", query: "" }],
      [() => client.approvePairing("p1", { name: "n", access: "shared" }), { method: "POST", path: "/api/devices/pairings/p1/approve", query: "", body: { name: "n", access: "shared" } }],
      [() => client.rejectPairing("p1"), { method: "POST", path: "/api/devices/pairings/p1/reject", query: "" }],
      [() => client.revokeDevice("n1"), { method: "DELETE", path: "/api/devices/n1", query: "" }],
      [() => client.getProjectEnvironment("p1"), { method: "GET", path: "/api/projects/p1/environment", query: "" }],
      [() => client.updateProjectEnvironment("p1", { spec: { format_version: 1, repositories: [], prebuild: { enabled: false } } }), { method: "PUT", path: "/api/projects/p1/environment", query: "", body: { spec: { format_version: 1, repositories: [], prebuild: { enabled: false } } } }],
      [() => client.listEnvironmentVersions("e1"), { method: "GET", path: "/api/environments/e1/versions", query: "" }],
      [() => client.rollbackEnvironment("e1", 2), { method: "POST", path: "/api/environments/e1/rollback", query: "", body: { version: 2 } }],
      [() => client.syncEnvironmentRepo("e1"), { method: "POST", path: "/api/environments/e1/sync-repo", query: "" }],
      [() => client.listPrebuilds("e1"), { method: "GET", path: "/api/environments/e1/prebuilds", query: "" }],
      [() => client.startPrebuild("e1", { test: true }), { method: "POST", path: "/api/environments/e1/prebuilds", query: "", body: { test: true } }],
      [() => client.getPrebuild("b1"), { method: "GET", path: "/api/prebuilds/b1", query: "" }],
      [() => client.whoami(), { method: "GET", path: "/api/auth/whoami", query: "" }],
      [() => client.listApiKeys(), { method: "GET", path: "/api/api-keys", query: "" }],
      [() => client.createApiKey({ name: "ci", scopes: ["gateway"] }), { method: "POST", path: "/api/api-keys", query: "", body: { name: "ci", scopes: ["gateway"] } }],
      [() => client.revokeApiKey("k1"), { method: "DELETE", path: "/api/api-keys/k1", query: "" }],
      [() => client.listBillingPlans(), { method: "GET", path: "/api/billing/plans", query: "" }],
      [() => client.getBillingAccount(), { method: "GET", path: "/api/billing/account", query: "" }],
      [() => client.listLedger({ limit: 10, before: "99" }), { method: "GET", path: "/api/billing/ledger", query: "?limit=10&before=99" }],
      [() => client.getBillingUsage({ from: "2026-12-01", groupBy: "day" }), { method: "GET", path: "/api/billing/usage", query: "?from=2026-12-01&groupBy=day" }],
      [() => client.topUp({ amountMicros: 5_000_000 }), { method: "POST", path: "/api/admin/billing/topup", query: "", body: { amountMicros: 5_000_000 } }],
      [() => client.changePlan({ planId: "pro" }), { method: "POST", path: "/api/admin/billing/plan", query: "", body: { planId: "pro" } }],
      [() => client.listPermissionConnectors(), { method: "GET", path: "/api/permissions/connectors", query: "" }],
      [() => client.discoverPermissionConnector("github"), { method: "POST", path: "/api/permissions/connectors/github/discover", query: "" }],
      [() => client.listGrants(), { method: "GET", path: "/api/grants", query: "" }],
      [() => client.createGrant({ connector: "github", principalType: "workspace", actions: ["read"] }), { method: "POST", path: "/api/grants", query: "", body: { connector: "github", principalType: "workspace", actions: ["read"] } }],
      [() => client.deleteGrant("g1"), { method: "DELETE", path: "/api/grants/g1", query: "" }],
      [() => client.checkGrant({ connector: "github", resource: "repo:a/b", action: "read", principalType: "workspace" }), { method: "POST", path: "/api/grants/check", query: "", body: { connector: "github", resource: "repo:a/b", action: "read", principalType: "workspace" } }],
      [() => client.getAdminOverview("7d"), { method: "GET", path: "/api/admin/overview", query: "?range=7d" }],
      [() => client.listAdminEvents({ machineId: "m1", severity: "error", limit: 3 }), { method: "GET", path: "/api/admin/events", query: "?machineId=m1&severity=error&limit=3" }],
      [() => client.listAdminRuns({ status: "failed" }), { method: "GET", path: "/api/admin/runs", query: "?status=failed" }],
      [() => client.getAdminTrace("t1"), { method: "GET", path: "/api/admin/runs/t1/trace", query: "" }],
      [() => client.getAdminStability("30d"), { method: "GET", path: "/api/admin/stability", query: "?range=30d" }],
      [() => client.listGatewayRequests({ apiKeyId: "k1" }), { method: "GET", path: "/api/admin/gateway", query: "?apiKeyId=k1" }],
      [() => client.listAuditLog({ action: "billing.topup" }), { method: "GET", path: "/api/admin/audit", query: "?action=billing.topup" }],
    ];
    for (const [call, expected] of cases) {
      calls.length = 0;
      await call();
      assert.deepEqual(calls, [{ body: undefined, ...expected }]);
    }
  });

  it("list methods return arrays from bare arrays, {items}, or junk", async () => {
    let payload: unknown = [{ id: "m1" }];
    const { client } = recordingClient(() => payload);
    assert.deepEqual(await client.listMachines(), [{ id: "m1" }]);
    payload = { items: [{ id: "k1" }] };
    assert.deepEqual(await client.listApiKeys(), [{ id: "k1" }]);
    payload = { nope: true };
    assert.deepEqual(await client.listGrants(), []);
  });
});
