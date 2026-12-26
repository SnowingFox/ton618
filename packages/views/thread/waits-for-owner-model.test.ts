import { expect, test } from "bun:test";
import { waitsForOwnerText } from "./waits-for-owner-model";

const update = (patch = {}) => ({ id: "n", kind: "crew_update" as const, threadCode: "TH-12", status: "completed", personName: "Bob", ...patch });

test("one line says what waits for the captain's owner", () => {
  expect(waitsForOwnerText([])).toBeNull();
  expect(waitsForOwnerText([update()])).toEqual({ text: "1 update waiting", hint: "Bob's crew TH-12 is done. It is read with your next message." });
  expect(waitsForOwnerText([update({ status: "question_requested" })])?.hint).toStartWith("Bob's crew TH-12 has a question.");
  expect(waitsForOwnerText([update({ status: "something new" })])?.hint).toStartWith("Bob's crew TH-12 has an update.");
  expect(waitsForOwnerText([update({ kind: "thread", status: undefined })])?.hint).toStartWith("Bob's crew TH-12 sent a message.");
  expect(waitsForOwnerText([update({ personName: undefined })])?.hint).toStartWith("Crew TH-12 is done.");
  expect(waitsForOwnerText([{ id: "n", kind: "outcome" }])?.hint).toStartWith("Another person set it off.");
  expect(waitsForOwnerText([update(), update({ threadCode: "TH-13" })])).toEqual({ text: "2 updates waiting", hint: "From Bob's crew. They are read with your next message." });
  expect(waitsForOwnerText([update(), update({ personName: "Ana" })])?.hint).toStartWith("From crew that other people set to work.");
});
