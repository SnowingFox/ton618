import { expect, test } from "bun:test";
import type { CloudMemorySandbox, CloudSandboxUsage } from "@ton618/core";
import { sandboxRows } from "./sandbox-rows";

const box = (id: string, over: Partial<CloudMemorySandbox> = {}) => ({ id, threadId: `th-${id}`, threadTitle: `Title ${id}`, projectId: "api", memoryMb: 4096, state: "running", working: false, ...over }) as CloudMemorySandbox;
const used = (id: string | undefined, seconds: number): CloudSandboxUsage["threads"][number] => ({ threadId: id && `th-${id}`, threadTitle: id && `Title ${id}`, projectId: id && "web", seconds, unitSeconds: 0, sandboxes: 1, micros: 0 });

test("what runs comes first, then what is paused, then who used the most, and nobody twice", () => {
  const rows = sandboxRows([box("a", { state: "paused" }), box("b")], [used("c", 900), used("b", 600), used(undefined, 300), used("a", 60)]);
  expect(rows.map((r) => [r.threadId, r.running, r.seconds, r.projectId])).toEqual([["th-b", true, 600, "api"], ["th-a", false, 60, "api"], ["th-c", false, 900, "web"]]);
});

test("everything that runs has a row, however many there are; the rest has six places", () => {
  const many = Array.from({ length: 9 }, (_, i) => box(String(i)));
  expect(sandboxRows([...many, box("p", { state: "paused" })], [used("z", 1)]).length).toBe(9);
  expect(sandboxRows([box("a")], Array.from({ length: 20 }, (_, i) => used(`t${i}`, i))).length).toBe(6);
});

test("a sandbox whose thread is hidden or gone has no name of it", () => {
  expect(sandboxRows([box("a", { threadId: undefined, threadTitle: undefined }), box("b", { threadId: undefined, threadTitle: undefined, noThread: true })], []).map((r) => [r.title, r.seconds])).toEqual([["A thread you can't open", undefined], ["No thread uses it any more", undefined]]);
});
