import { describe, expect, test } from "bun:test";
import { mentionsAsCodes, splitQuotedMessages } from "./quoted-message";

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

test("mentions become what the chat draws as a chip, and code stays", () => {
  const attachments = [
    { id: "1", kind: "captain" as const, name: "captain 11", ref: "TH-17", token: "captain:captain-11" },
    { id: "2", kind: "issue" as const, name: "Panel", ref: "TON-4", token: "issue:TON-4" },
    { id: "3", kind: "person" as const, name: "Ada", ref: "ada@example.com", token: "person:ada" },
  ];
  expect(mentionsAsCodes("Ask @captain:captain-11. See @issue:TON-4, @person:ada and @thread:TH-9: `@issue:TON-4`", attachments)).toBe(
    "Ask TH-17. See TON-4, @Ada and @thread:TH-9: `@issue:TON-4`",
  );
  expect(mentionsAsCodes("Ask @captain:x")).toBe("Ask @captain:x");
});
