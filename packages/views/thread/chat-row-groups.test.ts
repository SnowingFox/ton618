import { describe, expect, test } from "bun:test";
import type { SteerBlock, TurnRecord } from "@ton618/core";
import type { ChatRoom } from "../workstreams/chat-presentation";
import {
  CAPTAIN_ROW,
  INBOUND_ROW,
  chatPromptSender,
  chatTurnPlaces,
  joinsGroup,
  personRow,
  placeRows,
  steerRowSender,
  threadTurnPlaces,
  type ChatRow,
} from "./chat-row-groups";
import type { TurnSegment } from "./transcript-model";

const T0 = Date.parse("2026-12-22T10:00:00Z");
const min = (m: number) => T0 + m * 60_000;
const iso = (m: number) => new Date(min(m)).toISOString();
const room = { viewerId: "u-me", members: [], captain: { id: "c", name: "Cap" } } as unknown as ChatRoom;
const me = { userId: "u-me", name: "Me", isYou: true };
const ana = { userId: "u-ana", name: "Ana", isYou: false };
const captain = (start: number, end = start): ChatRow => ({ sender: CAPTAIN_ROW, named: true, startMs: min(start), endMs: min(end) });
const person = (id: string, at: number, patch: Partial<ChatRow> = {}): ChatRow => ({ sender: personRow(id), named: id !== "u-me", startMs: min(at), endMs: min(at), ...patch });
const inbound = (at: number): ChatRow => ({ sender: INBOUND_ROW, named: false, startMs: min(at), endMs: min(at) });
const steer = (patch: Partial<SteerBlock>): SteerBlock =>
  ({ id: "s", kind: "steer", seq: 1, turnId: "t", text: "hi", createdAt: iso(1), ...patch }) as SteerBlock;

/** "N" = name line, "A" = avatar, "|" = the larger gap above. */
const look = (rows: ChatRow[], prev?: ChatRow) =>
  placeRows(rows, prev).map((p) => `${p.gap ? "|" : ""}${p.name ? "N" : ""}${p.row.named && !joinsGroup(p.row, p.below) ? "A" : ""}`);

describe("message groups (TON-382)", () => {
  test("the name is on the first message of a group, the avatar on the last", () => {
    expect(look([captain(0), captain(1), captain(2)])).toEqual(["N", "", "A"]);
    expect(look([captain(0)])).toEqual(["NA"]);
    expect(look([person("u-ana", 0), person("u-ana", 1)])).toEqual(["N", "A"]);
  });

  test("someone else, an inbound row or another person ends the group", () => {
    expect(look([captain(0), person("u-ana", 1), captain(2)])).toEqual(["NA", "|NA", "|NA"]);
    expect(look([person("u-ana", 0), person("u-ben", 1)])).toEqual(["NA", "|NA"]);
    expect(look([captain(0), inbound(1), captain(2)])).toEqual(["NA", "|", "|NA"]);
  });

  test("your own messages have neither, and keep their spacing whatever the time between", () => {
    expect(look([person("u-me", 0), person("u-me", 60)])).toEqual(["", ""]);
    expect(look([inbound(0), inbound(60)])).toEqual(["", ""]);
  });

  test("more than 10 minutes between two messages starts a new group", () => {
    expect(look([captain(0), captain(10)])).toEqual(["N", "A"]);
    expect(look([captain(0), captain(10.1)])).toEqual(["NA", "|NA"]);
    // From the end of one to the start of the next: a long turn doesn't split when its reply lands.
    expect(look([captain(0, 30), captain(35, 90)])).toEqual(["N", "A"]);
    expect(look([{ ...captain(0), endMs: undefined }, { ...captain(5), startMs: undefined }])).toEqual(["N", "A"]);
  });

  test("a message from another app keeps its own origin mark", () => {
    const lark = person("u-ana", 1, { origin: "lark:Ops" });
    expect(look([person("u-ana", 0), lark, { ...lark, startMs: min(2) }])).toEqual(["NA", "|N", "A"]);
  });

  test("the row above can be in an earlier turn", () => {
    expect(look([captain(1)], captain(0))).toEqual(["A"]);
    expect(look([captain(1)], person("u-me", 0))).toEqual(["|NA"]);
  });
});

describe("who a row is from", () => {
  test("prompts: an inbound message, the sender, or nothing for an empty prompt", () => {
    expect(chatPromptSender({ userMessage: "x" }, true, me)).toBe(INBOUND_ROW);
    expect(chatPromptSender({ userMessage: "x" }, false, me)).toBe(personRow("u-me"));
    expect(chatPromptSender({ userMessage: "" }, false, me)).toBeUndefined();
  });

  test("steers follow how they are drawn", () => {
    expect(steerRowSender(steer({ source: { kind: "thread", threadId: "th", threadCode: "TH-1" } }), room, me)).toBe(INBOUND_ROW);
    expect(steerRowSender(steer({}), room, me)).toBe(personRow("u-me"));
    // Messages an old server folded together are one neutral block, whatever their text looks like.
    expect(steerRowSender(steer({ mergedSteerIds: ["a", "b"] }), room, ana)).toBe(INBOUND_ROW);
    // A person's own words stay theirs even when they quote a crew header.
    expect(steerRowSender(steer({ fromPerson: true, text: '[message from TH-1 "x"]\nlook' }), room, ana)).toBe(personRow("u-ana"));
    expect(steerRowSender(steer({ source: { kind: "connector", via: "lark" } }), room, ana)).toBe(personRow("u-ana"));
  });
});

const turn = (patch: Partial<TurnRecord> = {}) => ({ id: "t", userMessage: "Hi", startedAt: iso(0), completedAt: iso(3), ...patch }) as TurnRecord;
const seg = (start: number, end: number | undefined, steerAfter?: SteerBlock) =>
  ({ id: `seg-${start}`, startedAtMs: min(start), endedAtMs: end === undefined ? undefined : min(end), steerAfter }) as TurnSegment;

describe("the rows of one turn", () => {
  test("two captain rows around a hidden crew message are one group; the last row looks to the turn below", () => {
    const places = chatTurnPlaces({
      room, turn: turn(), prompt: undefined, person: me, segments: [seg(0, 2), seg(2, undefined)], captainShown: [true, true],
      legacySteers: undefined, prev: undefined, nextTurnId: "t2",
    });
    expect(places.segments.map((s) => s.captain?.name)).toEqual([true, false]);
    expect(places.segments[0]!.captain!.below).toBe(places.segments[1]!.captain!.row);
    expect(places.segments[0]!.captain!.belowTurnId).toBeUndefined();
    expect(places.segments[1]!.captain!.belowTurnId).toBe("t2");
    expect(places.head).toBe(places.segments[0]!.captain!.row);
    expect(places.tail).toBe(places.segments[1]!.captain!.row);
  });

  test("a teammate's message and the steer right after it are one group on their side", () => {
    const places = chatTurnPlaces({
      room, turn: turn(), prompt: personRow("u-ana"), person: ana, segments: [seg(0, 1, steer({})), seg(1, 3)], captainShown: [false, true],
      legacySteers: undefined, prev: captain(-1), nextTurnId: undefined,
    });
    expect(places.prompt).toMatchObject({ name: true, gap: true });
    expect(places.prompt!.below).toBe(places.segments[0]!.steer!.row);
    expect(places.segments[0]).toMatchObject({ captain: undefined, steer: { name: false, gap: false } });
    expect(places.segments[1]!.captain).toMatchObject({ name: true, gap: true });
  });

  test("a turn that draws no row has no head or tail", () => {
    const places = chatTurnPlaces({
      room, turn: turn(), prompt: undefined, person: me, segments: [seg(0, 1)], captainShown: [false], legacySteers: undefined, prev: captain(0), nextTurnId: "t2",
    });
    expect(places.head).toBeUndefined();
    expect(places.tail).toBeUndefined();
  });

  test("text-only steers of old turns count as rows too", () => {
    const places = chatTurnPlaces({
      room, turn: turn(), prompt: personRow("u-ana"), person: ana, segments: [seg(0, 3)], captainShown: [true],
      legacySteers: ["one", " ", "two", '[message from TH-1 "x"]\nlook'], prev: undefined, nextTurnId: undefined,
    });
    expect(places.legacy.map((p) => [p.row.sender, p.name])).toEqual([[personRow("u-ana"), true], [personRow("u-ana"), false], [INBOUND_ROW, false]]);
    expect(places.tail!.sender).toBe(INBOUND_ROW);
  });
});

describe("a captain writing into a crew thread", () => {
  const fromCaptain = { kind: "thread", relation: "captain", threadId: "cap", title: "Atlas" } as const;
  const message = { ...fromCaptain, body: "Do it", items: [] };
  test("its messages group until the crew does something", () => {
    const steers = [steer({ source: fromCaptain, text: "And this" }), steer({ id: "s2", source: fromCaptain, text: "One more", createdAt: iso(2) })];
    const places = threadTurnPlaces({ turn: turn(), inbound: message, segments: [seg(0, 1, steers[0]), seg(1, 2, steers[1]), seg(2, 3)], drawn: [false, true, true] });
    expect(places.prompt).toMatchObject({ name: true });
    expect(places.prompt!.below).toBe(places.segments[0]!.steer!.row);
    expect(places.segments[0]!.steer).toMatchObject({ name: false, after: "prompt" });
    // The crew worked before the third one.
    expect(places.segments[1]!.steer).toMatchObject({ name: true });
  });
  test("another thread's message is not the captain's", () => {
    const places = threadTurnPlaces({ turn: turn(), inbound: { ...message, relation: undefined }, segments: [seg(0, 1, steer({ source: fromCaptain }))], drawn: [false] });
    expect(places.prompt).toBeUndefined();
    expect(places.segments[0]!.steer).toMatchObject({ name: true });
  });
});
