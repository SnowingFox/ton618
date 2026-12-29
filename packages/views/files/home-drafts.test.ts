import { expect, test } from "bun:test";
import { dropHomeDrafts, homeDraft, saveHomeDraft, setHomeDraft } from "./home-drafts";

test("a save is done with the text it sent, not with what was typed since", async () => {
  const sent: string[] = [];
  const answer = Promise.withResolvers<void>();
  const save = (content: string) => { sent.push(content); return answer.promise; };
  setHomeDraft("cap", "SOUL.md", { text: "one", base: "old" });
  const first = saveHomeDraft("cap", "SOUL.md", save);
  setHomeDraft("cap", "SOUL.md", { ...homeDraft("cap", "SOUL.md")!, text: "one two" });
  await saveHomeDraft("cap", "SOUL.md", save); // a second one waits for the first
  answer.resolve();
  await first;
  expect([sent, homeDraft("cap", "SOUL.md")]).toEqual([["one"], { text: "one two", base: "one" }]);
  await saveHomeDraft("cap", "SOUL.md", save);
  expect([sent, homeDraft("cap", "SOUL.md")]).toEqual([["one", "one two"], undefined]);
});

test("a failed save keeps the text and can be tried again", async () => {
  setHomeDraft("cap", "a.md", { text: "new", base: "old" });
  await expect(saveHomeDraft("cap", "a.md", () => Promise.reject(new Error("offline")))).rejects.toThrow("offline");
  expect(homeDraft("cap", "a.md")).toEqual({ text: "new", base: "old", saving: false });
});

test("each captain has its own text, and a refusal ends only that captain's", () => {
  setHomeDraft("cap", "SOUL.md", { text: "mine", base: "" });
  setHomeDraft("cap2", "SOUL.md", { text: "other", base: "" });
  dropHomeDrafts("cap");
  expect([homeDraft("cap", "SOUL.md"), homeDraft("cap2", "SOUL.md")?.text]).toEqual([undefined, "other"]);
});
