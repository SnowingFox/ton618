import { describe, expect, test } from "bun:test";
import type { QueuedMessage, WorkstreamMember } from "@ton618/core";
import {
  countSteps,
  formatChatTime,
  formatChatTimeFull,
  groupQueued,
  holdNotice,
  membersLabel,
  messageOrigin,
  peopleQueue,
  resolveChatPerson,
  stripConnectorMetadata,
  turnSenderId,
} from "./workstream-model";

const MEMBERS: WorkstreamMember[] = [
  { userId: "u-ana", name: "Ana Ruiz", owner: true, avatarUrl: "https://x/ana.png" },
  { userId: "u-ben", name: "Ben Okafor" },
  { userId: "u-chi", name: "Chi Nguyen" },
];

describe("workstream chat model (TON-228)", () => {
  test("resolves senders: members, you, and people who left", () => {
    expect(resolveChatPerson("u-ben", MEMBERS, "u-ana")).toMatchObject({ name: "Ben Okafor", isYou: false });
    expect(resolveChatPerson("u-ana", MEMBERS, "u-ana")).toMatchObject({ name: "Ana Ruiz", isYou: true, avatarUrl: "https://x/ana.png" });
    expect(resolveChatPerson("u-gone", MEMBERS, "u-ana")).toMatchObject({ name: "Former member", isYou: false });
    expect(resolveChatPerson(undefined, MEMBERS, "u-ana").name).toBe("Former member");
  });

  test("an optimistic turn is the viewer's; a server turn needs its sender", () => {
    expect(turnSenderId({ id: "optimistic-1" }, "u-ana")).toBe("u-ana");
    expect(turnSenderId({ id: "t-1" }, "u-ana")).toBeUndefined();
    expect(turnSenderId({ id: "t-1", senderUserId: "u-ben" }, "u-ana")).toBe("u-ben");
  });

  test("strips connector metadata lines, keeps the person's words", () => {
    const text = [
      "[via lark · conversation c1 · from Ben · Billing v2 room]",
      "[recent group messages, for context only, oldest first]",
      "Chi: are we on track?",
      "[end of context]",
      "Can you map the coupons first? [we need them by Friday]",
      "[lark ids: chat=oc_1 message=om_2]",
      '[file "plan.pdf" key=fk_1: download with `ton connectors file`]',
      "[image img_1 (image/png) not attached; fetch with `ton connectors file`]",
    ].join("\n");
    expect(stripConnectorMetadata(text)).toBe("Can you map the coupons first? [we need them by Friday]");
    expect(stripConnectorMetadata("[from Ben]\nhello")).toBe("hello");
    expect(stripConnectorMetadata("plain message")).toBe("plain message");
  });

  test("origin mark only for chat connectors", () => {
    expect(messageOrigin({ kind: "connector", via: "lark", title: "Billing room" })).toEqual({ via: "lark", where: "Billing room" });
    expect(messageOrigin({ kind: "connector", via: "github" })).toEqual({ via: "" });
    expect(messageOrigin({ kind: "thread" })).toEqual({ via: "" });
    expect(messageOrigin(undefined)).toEqual({ via: "" });
  });

  test("members label", () => {
    expect(membersLabel([MEMBERS[0]!], "u-ana")).toBe("Only you");
    expect(membersLabel(MEMBERS, "u-ana")).toBe("You, Ben Okafor and Chi Nguyen");
    expect(membersLabel([...MEMBERS, { userId: "u-dee", name: "Dee" }], "u-ana")).toBe("You, Ben Okafor and 2 others");
  });

  test("queued messages group the way the server sends them", () => {
    const q = (id: string, sender: string, extra: Partial<QueuedMessage> = {}): QueuedMessage => ({
      id,
      threadId: "w1",
      senderUserId: sender,
      message: id,
      createdAt: "2026-12-19T10:00:00Z",
      ...extra,
    });
    const groups = groupQueued([
      q("1", "u-ben"),
      q("2", "u-ben"),
      q("3", "u-chi"),
      q("4", "u-chi", { source: { kind: "connector", via: "lark" } }),
      q("5", "u-chi", { intent: "outcome_new" }),
    ]);
    expect(groups.map((g) => g.map((m) => m.id))).toEqual([["1", "2"], ["3"], ["4"], ["5"]]);
  });

  test("counts folded steps", () => {
    expect(
      countSteps([
        { id: "a", kind: "thinking" },
        { id: "b", kind: "tool_call" },
        { id: "c", kind: "text" },
      ] as never),
    ).toBe(2);
  });

  test("formats chat hover timestamps (same-day clock vs earlier-day date+clock)", () => {
    const now = new Date(2026, 11, 20, 14, 0, 0).getTime();
    const sameDayIso = new Date(2026, 11, 20, 10, 39, 0).toISOString();
    const earlierDayIso = new Date(2026, 11, 19, 10, 39, 0).toISOString();
    const sameDay = formatChatTime(sameDayIso, now);
    const earlier = formatChatTime(earlierDayIso, now);
    expect(sameDay).toMatch(/10:39/);
    expect(sameDay).not.toContain(",");
    expect(earlier).toContain(",");
    expect(earlier).toMatch(/10:39/);
    expect(formatChatTime(undefined, now)).toBe("");
    expect(formatChatTime("not-a-date", now)).toBe("");
    expect(formatChatTimeFull(sameDayIso)).toMatch(/2026/);
    expect(formatChatTimeFull(undefined)).toBe("");
  });
});

describe("messages that wait for an update (TON-386)", () => {
  const q = (over: Partial<QueuedMessage>): QueuedMessage => ({
    id: "q", threadId: "t", senderUserId: "me", message: "hi", createdAt: "2026-12-22T10:00:00Z", held: true, ...over,
  });
  test("the sender reads that their message is saved", () => {
    expect(holdNotice([q({})], "me")).toBe("Updates are being installed. Your message is saved and will run afterwards.");
    expect(holdNotice([q({}), q({ id: "2" })], "me")).toContain("Your messages are saved");
    expect(holdNotice([q({ senderUserId: "other" })], "me")).toBe("Updates are being installed. Waiting messages run afterwards.");
    expect(holdNotice([q({ held: false })], "me")).toBeNull();
  });
  test("crew updates, timers and automations wait without a row", () => {
    const work = (["crew_update", "timer", "automation", "outcome"] as const).map((kind) => q({ source: { kind } }));
    expect(peopleQueue([...work, q({ id: "mine" })]).map((m) => m.id)).toEqual(["mine"]);
  });
  test("a message that could not start stands apart", () => {
    expect(groupQueued([q({ id: "1", held: false, startError: "offline" }), q({ id: "2" })])).toHaveLength(2);
  });
});
