import { describe, expect, test } from "bun:test";
import type { ChatBlock, ToolCallBlock } from "@ton618/core";
import {
  collectCrewReplies,
  crewUpdateItems,
  crewUpdateLabel,
  isCrewTraffic,
  pairCrewReplies,
  replyMatches,
  unpairedReplies,
  type CrewReplyEntry,
  type CrewUpdateItem,
  type SequencedItem,
} from "./crew-update-model";
import { resolveInboundMessage } from "./inbound-message-model";
import { runningCrew } from "./crew-live-line";

let seq = 0;
const tool = (over: Partial<ToolCallBlock>): ToolCallBlock => ({
  id: `b-${++seq}`,
  turnId: "t1",
  seq,
  kind: "tool_call",
  callId: `c${seq}`,
  toolName: "Bash",
  category: "shell",
  toolKind: "shell",
  status: "completed",
  input: {},
  startedAt: "2026-12-22T01:00:00Z",
  createdAt: "2026-12-22T01:00:00Z",
  ...over,
});
const record = (input: Record<string, unknown>) =>
  tool({ toolName: "ton618_crew_reply", toolKind: "crew_reply", display: "hidden", category: "other", input });
const bash = (command: string, output: unknown, status: ToolCallBlock["status"] = "completed") => tool({ input: { command }, output, status });
const TOLD = "Told thread 9a4c8526: started turn t-1  status=running";

describe("TON-349 crew update model", () => {
  test("crew updates and crew messages are crew traffic; captains, people, schedules and id-less senders are not", () => {
    expect(isCrewTraffic(resolveInboundMessage("[crew update]\n- TH-7 \"Fix\" [completed] — done"))).toBe(true);
    expect(isCrewTraffic(resolveInboundMessage("[message from TH-7 \"Fix\"]\nBlocked", { kind: "thread", threadId: "c7", threadCode: "TH-7" }))).toBe(true);
    expect(isCrewTraffic(resolveInboundMessage("[message from TH-1 \"aaa\"]\nhi", { kind: "thread", threadId: "cap", isBot: true }))).toBe(false);
    expect(isCrewTraffic(resolveInboundMessage("please ship it"))).toBe(false);
    expect(isCrewTraffic(resolveInboundMessage("[automation] Nightly\nrun"))).toBe(false);
    expect(isCrewTraffic(resolveInboundMessage("x", { kind: "thread" }))).toBe(false);
  });

  test("M3: a crew message keeps its whole body and files for expansion; the summary is line one", () => {
    const msg = resolveInboundMessage('[message from TH-9 "Docs"]\nWhich base branch?\nI see main and release/2.', { kind: "thread", threadId: "c9", threadCode: "TH-9", title: "Docs" })!;
    const pdf = { id: "a1", kind: "file" as const, name: "plan.pdf", mimeType: "application/pdf" };
    const [item] = crewUpdateItems(msg, [pdf]);
    expect(item!.summary).toBe("Which base branch?");
    expect(item!.body).toBe("Which base branch?\nI see main and release/2.");
    expect(item!.attachments).toEqual([pdf]);
    // Attachment-only message: the row still says what came.
    const only = resolveInboundMessage('[message from TH-9 "Docs"]', { kind: "thread", threadId: "c9", threadCode: "TH-9" })!;
    expect(crewUpdateItems(only, [pdf])[0]!.summary).toBe("1 attachment");
  });

  test("H1: server records are ids only; the model never reads text from them", () => {
    const replies = collectCrewReplies([record({ threadId: "c7", via: "tell", turnId: "x", text: "LEAK" })]);
    expect(replies).toHaveLength(1);
    expect(JSON.stringify(replies)).not.toContain("LEAK");
    expect(replies[0]).toMatchObject({ threadId: "c7", via: "tell" });
  });

  test("L4: a UUID prefix like abcdef12-1234 is an id, never a thread code", () => {
    const got = collectCrewReplies([bash("ton threads tell abcdef12-1234 'x'", "Told thread abcdef12: started turn t-1  status=running")]);
    expect(got).toHaveLength(1);
    expect(got[0]!.threadCode).toBeUndefined();
    expect(replyMatches(got[0]!, { threadId: "abcdef12-1234-4768-bf09-f68fb8944117", threadCode: "TH-7" })).toBe(true);
    // A real code still reads as a code.
    expect(collectCrewReplies([bash("ton threads tell th-12 'x'", "Told thread abcdef12: started turn t-1  status=running")])[0]!.threadCode).toBe("TH-12");
  });

  test("M6 v3: only the DELIVERED tell line counts; queued and bare lines don't; unique prefixes resolve", () => {
    const got = collectCrewReplies([
      bash("ton threads tell 3c34c340 'x'", "Told thread 3c34c340 (steered running turn t-1, status=queued)."),
      bash("ton threads tell 3c34c340 'x'", "Told thread 3c34c340: queued until the running turn ends."),
      bash("ton threads tell 3c34c340 'x'", "Told thread 3c34c340"),
      bash("ton threads tell 3c34c340-67d5 'x'", "Told thread 3c34c340: started turn t-9  status=running"),
    ]);
    expect(got).toHaveLength(1);
    expect(got[0]).toMatchObject({ idPrefix: "3c34c340-67d5", shortId: "3c34c340" });
    expect(replyMatches(got[0]!, { threadId: "3c34c340-67d5-4768-bf09-f68fb8944117" })).toBe(true);
    expect(replyMatches(got[0]!, { threadId: "3c34c340-0000-0000-0000-000000000000" })).toBe(false);
  });

  test("M6 v2: only an unambiguous single send with its own success line counts", () => {
    const got = collectCrewReplies([
      // Compound: first tell failed, second succeeded for another crew -> nothing.
      bash("ton threads tell TH-1 'a' ; ton threads tell TH-2 'b'", "Error: not found\nTold thread 2b2b2b2b: started turn t-2  status=running"),
      // A failed tell followed by unrelated JSON with a running status -> nothing.
      bash("ton threads tell TH-3 'x' && echo '{\"status\":\"running\"}'", '{"status":"running"}'),
      // Success line for a different id than the one in the command -> nothing.
      bash("ton threads tell 3c34c340-67d5-4768-bf09-f68fb8944117 'x'", "Told thread 9a4c8526: started turn t  status=running"),
      // A confirmed full id.
      bash("ton threads tell 3c34c340-67d5-4768-bf09-f68fb8944117 'x'", "Told thread 3c34c340: started turn t  status=running"),
    ]);
    expect(got.map((r) => [r.threadId, r.shortId])).toEqual([["3c34c340-67d5-4768-bf09-f68fb8944117", "3c34c340"]]);
    // A confirmed short id only matches a full id that starts with it.
    expect(replyMatches({ shortId: "3c34c340" }, { threadId: "3c34c340-67d5-4768-bf09-f68fb8944117" })).toBe(true);
    expect(replyMatches({ shortId: "3c34c340" }, { threadId: "9a4c8526-0000-0000-0000-000000000000" })).toBe(false);
    expect(replyMatches({ threadCode: "TH-7", shortId: "3c34c340" }, { threadId: "9a4c8526-x", threadCode: "TH-7" })).toBe(false);
  });

  test("M6: the fallback trusts only completed shell sends that show the CLI's success line", () => {
    const blocks: ChatBlock[] = [
      bash("ton threads tell TH-1 'ok'", TOLD),
      bash("ton threads tell TH-2 'running'", undefined, "running"),
      bash("ton threads tell TH-3 'denied'", undefined, "denied"),
      bash("ton threads tell TH-4 'cancelled'", undefined, "cancelled"),
      bash("ton threads tell TH-5 'failed'", "Error: thread not found", "error"),
      bash("ton threads tell TH-6 'no output'", ""),
      tool({ toolName: "Write", category: "edit", toolKind: "edit", input: { command: "ton threads tell TH-7 'x'" }, output: TOLD }),
      bash("ton threads answer th-8 q1 --answer q1=087", "Answered question q1 on thread 0c1a2b3d."),
      bash("echo ton threads tell TH-9 hi", TOLD),
    ];
    const got = collectCrewReplies(blocks);
    expect(got.map((r) => [r.threadCode, r.via])).toEqual([
      ["TH-1", "tell"],
      ["TH-8", "answer"],
    ]);
    expect(got.every((r) => !r.callId)).toBe(true);
  });

  test("M15 v5: a mixed-case verb never throws; only the CLI's own success line confirms a send", () => {
    expect(() => collectCrewReplies([bash('ton threads Tell TH-7 "hello"', "ok")])).not.toThrow();
    expect(collectCrewReplies([bash('ton threads Tell TH-7 "hello"', "ok"), bash("ton threads ANSWER th-8 q1", "done")])).toEqual([]);
    // Normalised once: a confirmed send reads the same whatever the case it was typed in.
    const got = collectCrewReplies([bash("ton threads Tell TH-7 'x'", TOLD)]);
    expect(got.map((r) => [r.threadCode, r.via])).toEqual([["TH-7", "tell"]]);
  });

  const item = (code: string, status: string, threadId = `id-${code}`): CrewUpdateItem => ({ threadId, threadCode: code, status });
  const reply = (code: string, s: number, threadId = `id-${code}`): CrewReplyEntry => ({ threadId, threadCode: code, via: "tell", seq: s, callId: `r${s}` });

  test("M7: replies pair in order; a later question stays pending; each reply is used once", () => {
    const requests: SequencedItem[] = [
      { item: item("TH-2", "question_requested"), seq: 0 },
      { item: item("TH-2", "question_requested"), seq: 10 },
    ];
    const pairs = pairCrewReplies(requests, [reply("TH-2", 5)]);
    expect(pairs.map((p) => p.reply?.seq)).toEqual([5, undefined]);
    expect(crewUpdateLabel(pairs)).toBe("needs_captain");
    // A reply that came before the second question can't answer it.
    expect(pairCrewReplies([{ item: item("TH-2", "question_requested"), seq: 10 }], [reply("TH-2", 5)])[0]!.reply).toBeUndefined();
    // Both answered in order.
    const both = pairCrewReplies(requests, [reply("TH-2", 5), reply("TH-2", 12)]);
    expect(both.map((p) => p.reply?.seq)).toEqual([5, 12]);
    expect(crewUpdateLabel(both)).toBe("answered");
  });

  test("M7: a completion-only report is never Answered; an unrelated reply shows once, unpaired", () => {
    const requests: SequencedItem[] = [{ item: item("TH-1", "completed"), seq: 0 }];
    const replies = [reply("TH-1", 3)];
    const pairs = pairCrewReplies(requests, replies);
    expect(crewUpdateLabel(pairs)).toBeNull();
    expect(pairs[0]!.reply).toBeUndefined();
    expect(unpairedReplies(pairs, replies)).toEqual(replies);
  });

  test("replies match by id when both have one (a reused code never cross-matches), else by code", () => {
    expect(replyMatches({ threadId: "c1" }, { threadId: "c1" })).toBe(true);
    expect(replyMatches({ threadId: "c5", threadCode: "TH-4" }, { threadId: "c4", threadCode: "TH-4" })).toBe(false);
    expect(replyMatches({ threadCode: "th-4" }, { threadId: "c4", threadCode: "TH-4" })).toBe(true);
  });

  test("live line: running crew by live status first, archived left out", () => {
    const crew = [
      { id: "a", title: "A", code: "TH-1", status: "idle" as const, archived: false },
      { id: "b", title: "B", code: "TH-2", status: "running" as const, archived: false },
      { id: "c", title: "C", code: "TH-3", status: "running" as const, archived: true },
      { id: "d", title: "D", code: "TH-4", status: "running" as const, archived: false },
    ];
    const live = new Map([["a", "awaiting_question"], ["d", "idle"]]);
    expect(runningCrew(crew, live).map((t) => t.id)).toEqual(["a", "b"]);
  });
});
