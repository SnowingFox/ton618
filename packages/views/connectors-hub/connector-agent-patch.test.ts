import { describe, expect, test } from "bun:test";
import type { CaptainCard, ExecutionTarget } from "@ton618/core";
import { NO_PROJECT } from "../captains/captain-dialog-model";
import { IN_CLOUD } from "../projects/machine-menu";
import {
  defaultConnectorRuntime,
  diffConnectorAgentPatch,
  isConnectorRuntimeReady,
} from "./connector-agent-patch";

const AT = "2026-12-28T10:00:00Z";

function makeTarget(id: string, status: ExecutionTarget["status"]): ExecutionTarget {
  return {
    id,
    name: id,
    kind: "local",
    nodeId: `node-${id}`,
    status,
    harnesses: [],
    createdAt: AT,
    updatedAt: AT,
  } as unknown as ExecutionTarget;
}

function makeCard(over: Partial<CaptainCard> = {}): CaptainCard {
  return {
    id: "agent-1",
    workspaceId: "ws-1",
    targetId: "",
    runOn: "cloud",
    cwd: "/workspace",
    title: "Initial helper",
    harness: "claude-code",
    modelKey: "claude-sonnet-5-6",
    routeId: "official",
    effort: "high",
    status: "idle",
    isCaptain: true,
    captainKind: "connector",
    projectId: "p-original",
    createdAt: AT,
    updatedAt: AT,
    lastActivityAt: AT,
    crewCount: 0,
    openCrewCount: 0,
    needsYou: false,
    ...over,
  } as CaptainCard;
}

describe("connector-agent-patch (TON-606 review fixes)", () => {
  test("defaultConnectorRuntime requires positive online status and rejects offline/unknown/probing/error (M3)", () => {
    const offline = makeTarget("tgt-off", "offline");
    const unknown = makeTarget("tgt-unk", "unknown");
    const probing = makeTarget("tgt-prb", "probing" as ExecutionTarget["status"]);
    const errored = makeTarget("tgt-err", "error");
    const online = makeTarget("tgt-on", "online");

    for (const bad of [offline, unknown, probing, errored]) {
      expect(defaultConnectorRuntime([bad], false, bad)).toBe("");
      expect(isConnectorRuntimeReady(bad.id, false, bad)).toBe(false);
    }
    expect(defaultConnectorRuntime([offline, unknown, errored, online], false, offline)).toBe("tgt-on");
    expect(defaultConnectorRuntime([offline], true, offline)).toBe(IN_CLOUD);

    expect(isConnectorRuntimeReady("tgt-on", false, online)).toBe(true);
    expect(isConnectorRuntimeReady(IN_CLOUD, false, undefined)).toBe(false);
    expect(isConnectorRuntimeReady(IN_CLOUD, true, undefined)).toBe(true);
  });

  test("diffConnectorAgentPatch omits untouched projectId on runtime-only edits (M1)", () => {
    const card = makeCard({ runOn: "cloud", targetId: "", projectId: "p-original" });
    const patch = diffConnectorAgentPatch(card, {
      runtime: "tgt-studio",
      projectId: "p-original",
      harness: "claude-code",
      modelKey: "claude-sonnet-5-6",
      routeId: "official",
    });
    expect(patch).toEqual({ runOn: "target", targetId: "tgt-studio" });
    expect("projectId" in (patch ?? {})).toBe(false);
  });

  test("diffConnectorAgentPatch captures rename and runtime change after Back (H2)", () => {
    const card = makeCard({ title: "Initial helper", runOn: "cloud", targetId: "", projectId: "" });
    const patch = diffConnectorAgentPatch(card, {
      name: "Studio helper",
      runtime: "tgt-studio",
      projectId: NO_PROJECT,
      harness: "claude-code",
      modelKey: "claude-sonnet-5-6",
      routeId: "official",
    });
    expect(patch).toEqual({
      name: "Studio helper",
      runOn: "target",
      targetId: "tgt-studio",
    });

    // Identical draft returns null (no redundant PATCH).
    expect(
      diffConnectorAgentPatch(card, {
        name: "Initial helper",
        runtime: IN_CLOUD,
        projectId: NO_PROJECT,
        harness: "claude-code",
        modelKey: "claude-sonnet-5-6",
        routeId: "official",
      }),
    ).toBeNull();
  });
});
