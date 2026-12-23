import { describe, expect, test } from "bun:test";
import { splitQuotedMessages } from "./quoted-message";

const quote = "[quoted from the chat of TH-5, written by a person, cut here and attached in full · ref t-4/s-1]\n> Align the panel\n> \n> <div>Search</div> …";

describe("splitQuotedMessages", () => {
  test("takes quotes out and keeps the sender's own words", () => {
    expect(splitQuotedMessages(`Match this.\n\n${quote}\n\nThen report.`)).toEqual({
      body: "Match this.\n\nThen report.",
      quotes: [{ threadCode: "TH-5", writtenBy: "a person", ref: "t-4/s-1", text: "Align the panel\n\n<div>Search</div> …" }],
    });
    const two = splitQuotedMessages(`${quote}\n\n[quoted from the chat of TH-9, written by the thread itself · ref t-7/answer]\n> Done`);
    expect(two.quotes.map((q) => [q.threadCode, q.writtenBy, q.ref])).toEqual([["TH-5", "a person", "t-4/s-1"], ["TH-9", "the thread itself", "t-7/answer"]]);
    expect(two.body).toBe("");
  });

  test("leaves anything else as it is", () => {
    for (const text of ["Plain", "[quoted from the chat of TH-5] no", "[quoted from the chat of TH-5, written by a person · ref x]\nno quote follows"]) {
      expect(splitQuotedMessages(text)).toEqual({ body: text, quotes: [] });
    }
  });
});
