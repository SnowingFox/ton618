import { describe, expect, test } from "bun:test";
import { HeldInput, MAX_HELD_INPUT, NEW_SHELL_NOTE, isTerminalReply, isTypedInput, settleHeldInput, shellReconnectDelayMs } from "./shell-held-input";

const held = (...parts: string[]) => {
  const h = new HeldInput();
  for (const part of parts) h.add(part);
  return h;
};

describe("what is typed while a terminal has no connection (TON-581)", () => {
  test("what the terminal answers by itself is not typed", () => {
    for (const data of ["\u001b[I", "\u001b[O", "\u001b[12;40R", "\u001b[?1;2c", "\u001b[0n", "\u001b]11;rgb:11/12/12\u001b\\", "\u001b[<0;10;5M", ""]) {
      expect([data, isTypedInput(data)]).toEqual([data, false]);
    }
    for (const data of ["l", "\r", "\u0003", "\u001b", "\u001b[A", "\u001bOP", "你", "\u001b[200~a paste\u001b[201~"]) {
      expect([data, isTypedInput(data)]).toEqual([data, true]);
    }
  });

  test("the pointer is no answer of the terminal", () => {
    expect([isTerminalReply("\u001b[12;40R"), isTerminalReply("\u001b[I"), isTerminalReply("\u001b[<0;10;5M"), isTerminalReply("l"), isTerminalReply("")]).toEqual([true, true, false, false, false]);
  });

  test("the shell it was typed for gets it, in its order", () => {
    const h = held("l", "s", "\r");
    expect(settleHeldInput(h, { reattached: true, hadShell: true, woke: false })).toEqual({ send: "ls\r", note: "" });
    expect(h.take()).toBe("");
  });

  test("the first shell of a tab gets what was typed while it opened", () => {
    expect(settleHeldInput(held("ls\r"), { reattached: false, hadShell: false, woke: false })).toEqual({ send: "ls\r", note: "" });
  });

  test("a new shell gets nothing of it, and the person reads that", () => {
    expect(settleHeldInput(held(":", "q", "\r"), { reattached: false, hadShell: true, woke: false })).toEqual({
      send: "",
      note: `${NEW_SHELL_NOTE} What you typed meanwhile was not sent.`,
    });
    expect(settleHeldInput(held(), { reattached: false, hadShell: true, woke: false, message: "New." })).toEqual({ send: "", note: "New." });
  });

  test("nobody misses the key that only woke the sandbox, but a paste or a second key", () => {
    const woke = { reattached: false, hadShell: true, woke: true, message: "New." };
    expect(settleHeldInput(held("x"), woke).note).toBe("New.");
    expect(settleHeldInput(held("make test"), woke).note).toContain("was not sent");
    expect(settleHeldInput(held("x", "y"), woke).note).toContain("was not sent");
  });

  test("what doesn't fit is refused whole", () => {
    const h = held("a");
    expect(h.add("b".repeat(MAX_HELD_INPUT))).toBe(false);
    expect(h.take()).toBe("a");
  });

  test("it goes on trying, at most every 15 seconds", () => {
    expect([0, 1, 2, 3, 4, 100].map(shellReconnectDelayMs)).toEqual([1000, 2000, 4000, 8000, 15000, 15000]);
  });
});
