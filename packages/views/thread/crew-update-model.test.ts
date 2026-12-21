import { describe, expect, test } from "bun:test";
import type { ChatBlock, ToolCallBlock } from "@ton618/core";
import {
  collectCrewReplies,
  crewUpdateItems,
  crewUpdateLabel,
  isCrewTrafficTurn,
  replyMatches,
  type CrewReplyEntry,
  type CrewUpdateItem,
} from "./crew-update-model";
import { resolveInboundMessage } from "./inbound-message-model";
import { runningCrew } from "./crew-live-line";

const tool = (over: Partial<ToolCallBlock>): ToolCallBlock => ({
  id: `b-${Math.random().toString(36).slice(2, 7)}`,
  turnId: "t1",
  seq: 1,
  kind: "tool_call",
  callId: "c1",
  toolName: "Bash",
  category: "shell",
  status: "completed",
  input: {},
  startedAt: "2026-12-22T01:00:00Z",
  createdAt: "2026-12-22T01:00:00Z",
  ...over,
});
const record = (input: Record<string, unknown>) =>
  tool({ toolName: "ton618_crew_reply", toolKind: "crew_reply", display: "hidden", category: "other", input });
const bash = (command: string, status: ToolCallBlock["status"] = "completed") => tool({ input: { command }, status });

describe("TON-349 crew update model", () => {
  test("crew updates and crew messages are crew traffic; captains, people and schedules are not", () => {
    expect(isCrewTrafficTurn(resolveInboundMessage("[crew update]\n- TH-7 \"Fix\" [completed] — done"))).toBe(true);
    expect(isCrewTrafficTurn(resolveInboundMessage("[message from TH-7 \"Fix\"]\nBlocked", { kind: "thread", threadId: "c7", threadCode: "TH-7" }))).toBe(true);
    expect(isCrewTrafficTurn(resolveInboundMessage("[message from TH-1 \"aaa\"]\nhi", { kind: "thread", threadId: "cap", isBot: true }))).toBe(false);
    expect(isCrewTrafficTurn(resolveInboundMessage("please ship it"))).toBe(false);
    expect(isCrewTrafficTurn(resolveInboundMessage("[automation] Nightly\nrun"))).toBe(false);
  });

  test("items come from the structured source in order; a crew message is one 'message' item", () => {
    const update = resolveInboundMessage("[crew update]", {
      kind: "crew_update",
      items: [
        { threadId: "c1", threadCode: "TH-1", title: "A", status: "completed", summary: "- merged #12" },
        { threadId: "c2", threadCode: "TH-2", title: "B", status: "question_requested" },
      ],
    })!;
    expect(crewUpdateItems(update).map((i) => [i.threadCode, i.status, i.summary])).toEqual([
      ["TH-1", "completed", "merged #12"],
      ["TH-2", "question_requested", undefined],
    ]);
    const msg = resolveInboundMessage("[message from TH-9 \"Docs\"]\n\nWhich base branch?\nmore", { kind: "thread", threadId: "c9", threadCode: "TH-9", title: "Docs" })!;
    expect(crewUpdateItems(msg)).toEqual([{ threadId: "c9", threadCode: "TH-9", title: "Docs", status: "message", summary: "Which base branch?" }]);
  });

  test("server records win over shell calls; shell calls are the fallback for older turns", () => {
    const blocks: ChatBlock[] = [
      bash(`ton threads tell TH-7 'Use 087 and restack'`),
      record({ threadId: "c7", threadCode: "TH-7", via: "tell", text: "Use 087 and restack" }),
    ];
    expect(collectCrewReplies(blocks)).toEqual([{ threadId: "c7", threadCode: "TH-7", title: undefined, via: "tell", text: "Use 087 and restack" }]);

    const legacy = collectCrewReplies([
      bash(`cd ~ && ton threads tell TH-7 'It'\\''s fine, merge it' --ai`),
      bash(`ton threads answer th-8 q1 --answer q1=087`),
      bash(`ton threads tell TH-9 "won't run"`, "error"),
      bash(`ton threads list --ai`),
    ]);
    expect(legacy).toEqual([
      { threadId: undefined, threadCode: "TH-7", via: "tell", text: "It's fine, merge it" },
      { threadId: undefined, threadCode: "TH-8", via: "answer", text: "Answered the question" },
    ]);
  });

  test("label: Needs captain until every asking crew thread got a reply; plain reports get none", () => {
    const items: CrewUpdateItem[] = [
      { threadId: "c1", threadCode: "TH-1", status: "completed" },
      { threadId: "c2", threadCode: "TH-2", status: "question_requested" },
      { threadId: "c3", threadCode: "TH-3", status: "failed" },
    ];
    const to = (threadCode: string): CrewReplyEntry => ({ threadCode, via: "tell", text: "ok" });
    expect(crewUpdateLabel(items, [])).toBe("needs_captain");
    expect(crewUpdateLabel(items, [to("TH-2")])).toBe("needs_captain");
    expect(crewUpdateLabel(items, [to("th-2"), to("TH-3")])).toBe("answered");
    expect(crewUpdateLabel([items[0]!], [])).toBeNull();
    expect(crewUpdateLabel([items[0]!], [to("TH-1")])).toBe("answered");
  });

  test("replies match by id, else by code (case-insensitive)", () => {
    expect(replyMatches({ threadId: "c1", via: "tell", text: "" }, { threadId: "c1" })).toBe(true);
    expect(replyMatches({ threadCode: "th-4", via: "tell", text: "" }, { threadId: "c4", threadCode: "TH-4" })).toBe(true);
    expect(replyMatches({ threadId: "c5", via: "tell", text: "" }, { threadId: "c4", threadCode: "TH-4" })).toBe(false);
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
