import { describe, expect, test } from "bun:test";
import type { Connector } from "@ton618/core";
import { validateLarkGroupId, workstreamLarkSummary } from "./lark-bound-group";

function makeLark(partial: Partial<Connector> = {}): Connector {
  return {
    id: "conn-1",
    kind: "lark",
    name: "Lark Bot",
    botId: "ws-thread-1",
    enabled: true,
    status: "running",
    firstMessageAt: "2026-12-19T10:00:00Z",
    lark: { appId: "cli_ws", domain: "lark", allowedUsers: [] },
    createdAt: "",
    updatedAt: "",
    ...partial,
  };
}

describe("workstream lark bound group model", () => {
  test("validateLarkGroupId accepts valid oc_ IDs and rejects invalid input", () => {
    expect(validateLarkGroupId(" oc_abc123 ")).toEqual({ ok: true, chatId: "oc_abc123" });
    expect(validateLarkGroupId("").ok).toBe(false);
    expect(validateLarkGroupId("ou_user123").ok).toBe(false);
    expect(validateLarkGroupId("oc_has space").ok).toBe(false);
    expect(validateLarkGroupId("oc_1").ok).toBe(false);
  });

  test("workstreamLarkSummary reflects unconnected, connected-unbound, bound, paused, and error states", () => {
    expect(workstreamLarkSummary([], "ws-thread-1")).toEqual({ statusText: "Bind a Lark group" });

    const unbound = makeLark();
    expect(workstreamLarkSummary([unbound], "ws-thread-1").statusText).toBe("Pick a group");

    const bound = makeLark({
      lark: { appId: "cli_ws", domain: "lark", boundGroupId: "oc_team_1", boundGroupName: "Payments" },
    });
    const boundSummary = workstreamLarkSummary([bound], "ws-thread-1");
    expect(boundSummary.boundGroupId).toBe("oc_team_1");
    expect(boundSummary.boundGroupName).toBe("Payments");
    expect(boundSummary.statusText).toBe("Payments");

    const paused = makeLark({
      enabled: false,
      status: "disabled",
      lark: { appId: "cli_ws", domain: "lark", boundGroupId: "oc_team_1" },
    });
    expect(workstreamLarkSummary([paused], "ws-thread-1").statusText).toBe("Paused");

    const errored = makeLark({ status: "error", lastError: "bad token" });
    expect(workstreamLarkSummary([errored], "ws-thread-1").statusText).toBe("Needs attention");
  });
});
