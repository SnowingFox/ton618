import { ApiError, authorize, errorResponse, json, readJSONObject } from "./http";
import { REGISTRY_NAME } from "./registry";
import { deleteSnapshot, snapshotDeletionConfigured } from "./snapshots";
import type { Env, Reply } from "./types";
import { parseExec, parseGenerationParam, parseKeepAlive, parseSnapshot, parseStart, parseStop, validateMachineId, validateSnapshotId } from "./validate";

export const API_VERSION = "v1";

type MachineAction = "start" | "keepalive" | "snapshot" | "stop" | "exec";

/** A matched route. Kept separate from dispatch so the table is unit-testable. */
export type Route =
  | { kind: "health" }
  | { kind: "list" }
  | { kind: "get"; machineId: string }
  | { kind: "delete"; machineId: string }
  | { kind: "action"; machineId: string; action: MachineAction }
  | { kind: "deleteSnapshot"; snapshotId: string };

const ACTIONS: ReadonlySet<string> = new Set<MachineAction>(["start", "keepalive", "snapshot", "stop", "exec"]);

/**
 * Matches method + path. Returns a Route, a 405 when the path exists with another method, or
 * null for an unknown path. Path segments are percent-decoded before validation.
 */
export function matchRoute(method: string, pathname: string): Route | { kind: "methodNotAllowed"; allow: string } | null {
  const parts = pathname.replace(/\/+$/, "").split("/").slice(1);
  if (parts[0] !== API_VERSION) return null;
  const rest = parts.slice(1).map(decodeSegment);
  const m = method.toUpperCase();
  const allow = (allowed: string, route: Route) => (m === allowed || (allowed === "GET" && m === "HEAD") ? route : { kind: "methodNotAllowed" as const, allow: allowed });

  if (rest.length === 1 && rest[0] === "health") return allow("GET", { kind: "health" });
  if (rest[0] === "machines") {
    if (rest.length === 1) return allow("GET", { kind: "list" });
    const id = rest[1];
    if (id === undefined) return null;
    if (rest.length === 2) {
      if (m === "GET" || m === "HEAD") return { kind: "get", machineId: id };
      if (m === "DELETE") return { kind: "delete", machineId: id };
      return { kind: "methodNotAllowed", allow: "GET, DELETE" };
    }
    const action = rest[2];
    if (rest.length === 3 && action !== undefined && ACTIONS.has(action)) {
      return allow("POST", { kind: "action", machineId: id, action: action as MachineAction });
    }
    return null;
  }
  if (rest[0] === "snapshots" && rest.length === 2 && rest[1] !== undefined) {
    return allow("DELETE", { kind: "deleteSnapshot", snapshotId: rest[1] });
  }
  return null;
}

function decodeSegment(s: string): string {
  try {
    return decodeURIComponent(s);
  } catch {
    return s;
  }
}

export async function handle(request: Request, env: Env): Promise<Response> {
  const url = new URL(request.url);
  const route = matchRoute(request.method, url.pathname);
  if (route === null) return errorResponse(404, "not_found", `no route for ${request.method} ${url.pathname}`);
  // Authenticate before revealing anything else about the API surface.
  const denied = await authorize(request, env.TON618_CF_TOKEN);
  if (denied) return denied;
  if (route.kind === "methodNotAllowed") {
    return errorResponse(405, "method_not_allowed", `use ${route.allow}`, { allow: route.allow });
  }
  try {
    return await dispatch(route, request, env);
  } catch (err) {
    if (err instanceof ApiError) return errorResponse(err.status, err.code, err.message);
    console.error("machines-worker: request failed", err);
    return errorResponse(500, "internal", err instanceof Error ? err.message : String(err));
  }
}

async function dispatch(route: Route, request: Request, env: Env): Promise<Response> {
  const now = Date.now();
  switch (route.kind) {
    case "health":
      return json(200, { ok: true, version: API_VERSION, snapshotDeletion: snapshotDeletionConfigured(env), time: new Date(now).toISOString() });
    case "list": {
      const machines = await env.REGISTRY.getByName(REGISTRY_NAME).list();
      return json(200, {
        machines: machines.map((m) => ({
          machineId: m.machineId,
          generation: m.generation,
          state: m.state,
          ...(m.snapshotId ? { snapshotId: m.snapshotId } : {}),
          updatedAt: new Date(m.updatedAt).toISOString(),
        })),
      });
    }
    case "deleteSnapshot":
      return json(200, await deleteSnapshot(env, validateSnapshotId(route.snapshotId)));
    case "get":
      return fromReply(await stub(env, route.machineId).inspect());
    case "delete": {
      const generation = parseGenerationParam(new URL(request.url).searchParams.get("generation"));
      return fromReply(await stub(env, route.machineId).destroy(generation));
    }
    case "action": {
      const sandbox = stub(env, route.machineId);
      const body = await readJSONObject(request);
      switch (route.action) {
        case "start":
          return fromReply(await sandbox.start(parseStart(body, now)));
        case "keepalive":
          return fromReply(await sandbox.keepAlive(parseKeepAlive(body, now)));
        case "snapshot":
          return fromReply(await sandbox.snapshot(parseSnapshot(body)));
        case "stop":
          return fromReply(await sandbox.stop(parseStop(body)));
        case "exec":
          return fromReply(await sandbox.exec(parseExec(body)));
      }
    }
  }
}

function stub(env: Env, machineId: string) {
  return env.MACHINES.getByName(validateMachineId(machineId));
}

function fromReply(r: Reply): Response {
  return json(r.status, r.body);
}
