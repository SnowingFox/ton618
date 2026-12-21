import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import type { SteerBlock } from "@ton618/core";
import type { ChatRoom } from "../workstreams/chat-presentation";
import {
  CAPTAIN_ROW,
  ChatRowGap,
  INBOUND_ROW,
  chatPromptRow,
  isSenderChange,
  personRow,
  steerRowSender,
} from "./chat-row-rhythm";

const room = { viewerId: "u-me", members: [], captain: { id: "c", name: "Cap" } } as unknown as ChatRoom;
const me = { userId: "u-me", name: "Me", isYou: true };
const steer = (patch: Partial<SteerBlock>): SteerBlock =>
  ({ id: "s", kind: "steer", seq: 1, turnId: "t", text: "hi", ...patch }) as SteerBlock;

describe("chat message rhythm (TON-335)", () => {
  test("same sender sits close; a change of sender gets the larger gap", () => {
    expect(isSenderChange(personRow("u-me"), personRow("u-me"))).toBe(false);
    expect(isSenderChange(personRow("u-me"), CAPTAIN_ROW)).toBe(true);
    expect(isSenderChange(personRow("u-me"), personRow("u-ana"))).toBe(true);
    expect(isSenderChange(INBOUND_ROW, INBOUND_ROW)).toBe(false);
    expect(isSenderChange(undefined, CAPTAIN_ROW)).toBe(false);
  });

  test("the gap is a spacer only on a sender change", () => {
    expect(renderToStaticMarkup(<ChatRowGap prev={personRow("u-me")} next={personRow("u-me")} />)).toBe("");
    expect(renderToStaticMarkup(<ChatRowGap prev={personRow("u-me")} next={CAPTAIN_ROW} />)).toContain('data-slot="chat-row-gap"');
  });

  test("prompt rows: inbound messages, the sender, or nothing for an empty prompt", () => {
    expect(chatPromptRow({ userMessage: "x" }, true, me)).toBe(INBOUND_ROW);
    expect(chatPromptRow({ userMessage: "x" }, false, me)).toBe(personRow("u-me"));
    expect(chatPromptRow({ userMessage: "" }, false, me)).toBeUndefined();
  });

  test("steer rows: an agent's steer is inbound, an owner's steer is a person", () => {
    expect(steerRowSender(steer({ source: { kind: "thread", threadId: "th", threadCode: "TH-1" } }), room, me)).toBe(INBOUND_ROW);
    expect(steerRowSender(steer({}), room, me)).toBe(personRow("u-me"));
  });
});
