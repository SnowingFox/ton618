import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { QueryClient } from "@tanstack/react-query";
import type { CloudSandbox } from "../protocol/cloud";
import { withAnsweredState, writeCloudSandbox } from "./cloud-sandbox-answer";
import { queryKeys } from "./query-key-factory";

/** Where each field of a sandbox comes from after an action. A new field has to say it here. */
const FROM: Record<keyof CloudSandbox, "answer" | "read" | "counted"> = {
  state: "answer", display: "answer", busy: "answer", unavailable: "answer", startedAt: "answer", pausedAt: "answer", expiresAt: "answer", endedAt: "answer",
  endReason: "answer", used: "answer", useCount: "answer", failure: "answer", savesFirst: "answer", keepUntil: "answer", lastRunningAt: "answer", runSeconds: "answer", meteredAt: "answer",
  id: "read", workspaceId: "read", ownerUserId: "read", ownerName: "read", kind: "read", projectId: "read", projectName: "read", provider: "read", providerLabel: "read",
  serviceId: "read", serviceName: "read", requestId: "read", providerRef: "read", serviceProblem: "read", attempts: "read", region: "read", template: "read", startedFrom: "read",
  size: "read", vcpu: "read", memoryMb: "read", diskMb: "read", stateReason: "read", pauseMode: "read", agentConnected: "read", requestedAt: "read", lastActiveAt: "read",
  costMicros: "read", runs: "read", error: "read", spare: "read", warned: "read", workLost: "read", savedAt: "read", pauseError: "read", setupSteps: "read",
  threadId: "counted", thread: "counted", sharedWith: "counted", sharedHidden: "counted", sharedClosed: "counted", leftUnsaved: "counted", leftUnsavedHidden: "counted", noThread: "counted", wasShared: "counted",
};
const all = (value: string) => Object.fromEntries(Object.entries(FROM).filter(([, from]) => from !== "counted").map(([key]) => [key, `${value} ${key}`])) as unknown as CloudSandbox;
const thread = (id: string) => ({ id, code: id.toUpperCase(), title: `Title of ${id}` });

describe("the answer of an action on a sandbox (TON-468)", () => {
  it("brings the state, and everything else stays as it was read", () => {
    const now = withAnsweredState({ ...all("shown"), id: "sbx_1" }, { ...all("answered"), id: "sbx_1" });
    for (const [key, from] of Object.entries(FROM)) {
      if (from !== "counted" && key !== "id") assert.equal(now[key as keyof CloudSandbox], `${from === "answer" ? "answered" : "shown"} ${key}`, key);
    }
  });

  it("adds no thread, takes away those that are gone, and counts the others", () => {
    const answer = { ...all("a"), threadId: "th-1", thread: thread("th-1"), sharedWith: [thread("th-2"), thread("th-3")], sharedHidden: 1 };
    const limited = withAnsweredState(all("s"), answer);
    assert.deepEqual([limited.threadId, limited.thread, limited.sharedWith, limited.sharedHidden], [undefined, undefined, undefined, 3]);
    const known = withAnsweredState({ ...all("s"), threadId: "th-1", thread: thread("th-1"), sharedWith: [thread("th-2"), thread("th-9")] }, answer);
    assert.deepEqual([known.thread?.id, known.sharedWith?.map((t) => t.id), known.sharedHidden], ["th-1", ["th-2"], 2]);
    const moved = withAnsweredState({ ...all("s"), threadId: "th-1", thread: thread("th-1") }, { ...answer, threadId: "th-2", thread: thread("th-2") });
    assert.deepEqual([moved.threadId, moved.thread], [undefined, undefined]);
  });

  it("clears an ended sandbox from its threads, and shows a new one only where a thread was read", () => {
    const client = new QueryClient();
    const sandbox = (id: string, patch: Partial<CloudSandbox> = {}) => ({ ...all("x"), id, state: "running", threadId: "th-1", thread: thread("th-1"), requestedAt: "2026-12-20T10:00:00Z", ...patch }) as CloudSandbox;
    const at = (id: string) => client.getQueryData<CloudSandbox | null>(queryKeys.cloud.thread(id));
    for (const id of ["th-1", "th-2"]) client.setQueryData(queryKeys.cloud.thread(id), sandbox("sbx_1"));
    writeCloudSandbox(client, sandbox("sbx_1", { state: "killed" }));
    assert.deepEqual([at("th-1"), at("th-2")], [null, null]);
    writeCloudSandbox(client, sandbox("sbx_2"));
    assert.deepEqual([at("th-1")?.id, at("th-1")?.state, at("th-1")?.thread], ["sbx_2", "running", undefined]);
    writeCloudSandbox(client, sandbox("sbx_3", { threadId: "th-7" }));
    assert.equal(at("th-7"), undefined);
  });
});
