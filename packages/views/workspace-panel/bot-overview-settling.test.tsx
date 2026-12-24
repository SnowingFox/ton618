import { describe, expect, test } from "bun:test";
import { createDefaultQueryClient, queryKeys } from "@ton618/core";
import { overviewIsSettling, overviewSectionKeys } from "./bot-overview-settling";

describe("Overview settles once (TON-345 L2)", () => {
  test("section keys match the hooks the Overview and panel mount (no key the gate could wait on forever)", () => {
    const keys = overviewSectionKeys("cap-1", { integrations: true, drive: true }).map((k) => JSON.stringify(k));
    expect(keys).toContain(JSON.stringify(queryKeys.issues.list({ captainId: "cap-1", limit: 250 })));
    expect(keys).toContain(JSON.stringify(queryKeys.captains.crew("cap-1")));
    // They come from GitHub: nothing else waits for them (TON-485).
    expect(keys).not.toContain(JSON.stringify(queryKeys.bots.prs("cap-1")));
    expect(keys).toContain(JSON.stringify(queryKeys.flows.list({ captainId: "cap-1", state: "active", limit: 60 })));
    expect(keys).toContain(JSON.stringify(queryKeys.drive.summary("cap-1")));
    expect(keys).toContain(JSON.stringify(queryKeys.connectors.integrations("cap-1")));
    const workstream = overviewSectionKeys("ws-1", { integrations: false, drive: true }).map((k) => JSON.stringify(k));
    expect(workstream).not.toContain(JSON.stringify(queryKeys.connectors.integrations("ws-1")));
  });

  test("holds while any section is loading; opens once all have data or an error", () => {
    const client = createDefaultQueryClient();
    const cache = client.getQueryCache();
    const keys = [["a"], ["b"]] as const;
    expect(overviewIsSettling(cache, keys)).toBe(true);
    client.setQueryData(["a"], []);
    expect(overviewIsSettling(cache, keys)).toBe(true);
    // An error settles a section too (it renders nothing or its error state).
    cache.build(client, { queryKey: ["b"] }).setState({ status: "error", error: new Error("404"), data: undefined });
    expect(overviewIsSettling(cache, keys)).toBe(false);
    client.setQueryData(["b"], { ok: true });
    expect(overviewIsSettling(cache, keys)).toBe(false);
  });
});
