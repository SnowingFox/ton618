import { expect, test } from "bun:test";
import { waitsForOwnerText } from "./waits-for-owner-model";

const update = (patch = {}) => ({ id: "n", kind: "crew_update" as const, threadCode: "TH-12", status: "completed", personName: "Bob", ...patch });

test("one line says what waits for the captain's owner", () => {
  expect(waitsForOwnerText([])).toBeNull();
  expect(waitsForOwnerText([update()])).toBe("Bob's crew TH-12 is done. It is read with your next message.");
  expect(waitsForOwnerText([update({ status: "question_requested" })])).toStartWith("Bob's crew TH-12 has a question.");
  expect(waitsForOwnerText([update({ status: "something new" })])).toStartWith("Bob's crew TH-12 has an update.");
  expect(waitsForOwnerText([update({ kind: "thread", status: undefined })])).toStartWith("Bob's crew TH-12 sent a message.");
  expect(waitsForOwnerText([update({ personName: undefined })])).toStartWith("Crew TH-12 is done.");
  expect(waitsForOwnerText([{ id: "n", kind: "outcome" }])).toStartWith("An update that another person set off is waiting.");
  expect(waitsForOwnerText([update(), update({ threadCode: "TH-13" })])).toBe("2 updates from Bob's crew are waiting. They are read with your next message.");
  expect(waitsForOwnerText([update(), update({ personName: "Ana" })])).toStartWith("2 updates from crew that other people set to work are waiting.");
  // The next message leaves these behind, so the line doesn't say that it reads them (TON-541).
  const readNow = true;
  expect(waitsForOwnerText([update({ readNow })])).toBe("Bob's crew TH-12 is done.");
  expect(waitsForOwnerText([{ id: "n", kind: "outcome", readNow }])).toBe("An update is waiting.");
  expect(waitsForOwnerText([update({ readNow }), update({ readNow, personName: undefined })])).toBe("2 updates are waiting.");
  expect(waitsForOwnerText([update({ readNow }), update()])).toBe("2 updates from Bob's crew are waiting.");
});
