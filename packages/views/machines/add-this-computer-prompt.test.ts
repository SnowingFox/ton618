import { describe, expect, test } from "bun:test";
import { shouldAskToAddComputer } from "./add-this-computer-prompt";

describe("ask once before adding this computer (TON-146 R3)", () => {
  test("only when signed in to a remote server and not yet answered", () => {
    expect(shouldAskToAddComputer({ mode: "remote", signedIn: true, enrollPending: true })).toBe(true);
    expect(shouldAskToAddComputer({ mode: "remote", signedIn: true, enrollPending: false })).toBe(false);
    expect(shouldAskToAddComputer({ mode: "remote", signedIn: true })).toBe(false);
    expect(shouldAskToAddComputer({ mode: "remote", signedIn: false, enrollPending: true })).toBe(false);
    expect(shouldAskToAddComputer({ mode: "local", signedIn: true, enrollPending: true })).toBe(false);
    expect(shouldAskToAddComputer(null)).toBe(false);
  });
});
