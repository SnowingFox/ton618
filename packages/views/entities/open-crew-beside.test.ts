import { expect, test } from "bun:test";
import { useShellStore } from "@ton618/core";
import { openCrewBeside, opensBesideCaptain } from "./open-crew-beside";

const page = { pageThreadId: "cap-1", captainId: "cap-1", threadCaptainId: "cap-1", isPhone: false };

test("only the captain's own crew, on the captain's page, opens beside the chat", () => {
  expect(opensBesideCaptain(page)).toBe(true);
  expect(opensBesideCaptain({ ...page, threadCaptainId: "cap-2" })).toBe(false);
  expect(opensBesideCaptain({ ...page, threadCaptainId: undefined })).toBe(false);
  // A crew thread's own page (its captain is another thread), and a page with no captain.
  expect(opensBesideCaptain({ ...page, pageThreadId: "crew-1" })).toBe(false);
  expect(opensBesideCaptain({ ...page, captainId: undefined, threadCaptainId: undefined })).toBe(false);
});

test("a phone always goes to the full page", () => {
  expect(opensBesideCaptain({ ...page, isPhone: true })).toBe(false);
});

test("opening asks the captain's page for a crew tab", () => {
  openCrewBeside("cap-1", "crew-7");
  expect(useShellStore.getState().rightPanel).toEqual({ kind: "crew", threadId: "cap-1", crewId: "crew-7" });
  useShellStore.getState().closeRightPanel();
});
