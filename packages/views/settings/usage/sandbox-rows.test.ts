import { expect, test } from "bun:test";
import type { CloudMemorySandbox, CloudSandboxUsage } from "@ton618/core";
import { sandboxRows } from "./sandbox-rows";

const box = (id: string, over: Partial<CloudMemorySandbox> = {}) => ({ id, threadId: `th-${id}`, threadTitle: `Title ${id}`, projectId: "api", memoryMb: 4096, state: "running", working: false, ...over }) as CloudMemorySandbox;
const used = (id: string | undefined, seconds: number): CloudSandboxUsage["threads"][number] => ({ threadId: id && `th-${id}`, threadTitle: id && `Title ${id}`, projectId: id && "web", seconds, unitSeconds: 0, sandboxes: 1, micros: 0 });

test("what runs comes first, then what is paused, then who used the most, and nobody twice", () => {
  const { rows, first } = sandboxRows([box("a", { state: "paused" }), box("b")], [used("c", 900), used("b", 600), used(undefined, 300), used("a", 60)]);
  expect(rows.map((r) => [r.threadId, r.running, r.seconds, r.projectId])).toEqual([["th-b", true, 600, "api"], ["th-a", false, 60, "api"], ["th-c", false, 900, "web"], [undefined, false, 300, undefined]]);
  expect([rows.at(-1)!.title, first]).toEqual(["Your other threads", 4]);
});

test("everything that runs has a place at once, the rest six; one row alone is never left out", () => {
  const many = Array.from({ length: 9 }, (_, i) => box(String(i))), threads = (n: number) => Array.from({ length: n }, (_, i) => used(`t${i}`, i));
  expect(sandboxRows([...many, box("p", { state: "paused" })], threads(3))).toMatchObject({ first: 9, rows: { length: 13 } });
  expect(sandboxRows([box("a")], threads(20)).first).toBe(6);
  expect(sandboxRows([box("a")], threads(6)).first).toBe(7);
});

test("a sandbox whose thread is hidden or gone has no name of it", () => {
  expect(sandboxRows([box("a", { threadId: undefined, threadTitle: undefined }), box("b", { threadId: undefined, threadTitle: undefined, noThread: true })], []).rows.map((r) => [r.title, r.seconds])).toEqual([["A thread you can't open", undefined], ["No thread uses it any more", undefined]]);
});
