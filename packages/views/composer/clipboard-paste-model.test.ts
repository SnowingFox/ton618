import { describe, expect, test } from "bun:test";
import {
  countPasteLines,
  isLargePaste,
  isPlainPasteKey,
  largePasteText,
  pasteLabel,
  pasteSizeLabel,
} from "./clipboard-paste-model";
import { commandEnd, resolveComposerSubmitAction } from "./composer-logic";

const clipboard = (text: string, names: string[] = []): DataTransfer =>
  ({
    getData: (type: string) => (type === "text/plain" ? text : ""),
    items: [],
    files: names.map((name) => new File(["x"], name)),
  }) as unknown as DataTransfer;

const lines = (n: number): string => Array.from({ length: n }, (_, i) => `l${i}`).join("\n");

describe("which pastes become a chip (TON-220)", () => {
  test("40 lines or 4000 characters, also on one line; the last newline is not a line (TON-494)", () => {
    for (const n of [1, 5, 39]) expect(isLargePaste(lines(n))).toBe(false);
    expect(isLargePaste(`${lines(39)}\n`)).toBe(false);
    expect(isLargePaste(lines(40))).toBe(true);
    expect(isLargePaste("x".repeat(3999))).toBe(false);
    expect(isLargePaste("x".repeat(4000))).toBe(true);
    expect(isLargePaste("\n".repeat(400))).toBe(false);
    expect(isLargePaste("")).toBe(false);
  });

  test("the text is kept whole, with the line ends a text box uses", () => {
    expect(largePasteText(clipboard(`  a\r\nb\rc\n${lines(37)}\r\n`))).toBe(`  a\nb\nc\n${lines(37)}\n`);
    expect(largePasteText(clipboard("short"))).toBeUndefined();
    expect(largePasteText(null)).toBeUndefined();
  });

  test("copied files are not a pasted text, but text copied with an image is", () => {
    const names = Array.from({ length: 40 }, (_, i) => `${i}.png`);
    expect(largePasteText(clipboard(names.join("\n"), names))).toBeUndefined();
    expect(largePasteText(clipboard(names.map((n) => `/home/me/${n}`).join("\n"), names))).toBeUndefined();
    expect(largePasteText(clipboard(names.map((n) => `C:\\pics\\${n}`).join("\n"), names))).toBeUndefined();
    expect(largePasteText(clipboard(lines(40), ["a.png"]))).toBe(lines(40));
  });

  test("a prompt that opens with a command, and copied @mention chips, stay in the text box", () => {
    const rest = `\n${lines(39)}`;
    for (const text of [`/plan Fix it${rest}`, `  /side why${rest}`, `Ask @\u2007ton618 first${rest}`]) {
      expect(largePasteText(clipboard(text))).toBeUndefined();
    }
    for (const text of [`Fix /plan mode${rest}`, `Ask @captain:ton618 first${rest}`, `a@b.com${rest}`]) {
      expect(largePasteText(clipboard(text))).toBe(text);
    }
  });

  test("labels", () => {
    expect(countPasteLines("a\nb\n")).toBe(2);
    expect(pasteLabel("x".repeat(900))).toBe("Clipboard (1 line)");
    expect(pasteLabel(Array(1248).fill("x").join("\n"))).toBe("Clipboard (1,248 lines)");
    expect(pasteSizeLabel("é".repeat(1024))).toBe("2.0 KB");
  });

  test("Cmd/Ctrl+Shift+V is paste as plain text on every keyboard layout", () => {
    const key = { key: "V", code: "KeyV", metaKey: true, ctrlKey: false, shiftKey: true };
    expect(isPlainPasteKey(key)).toBe(true);
    expect(isPlainPasteKey({ ...key, metaKey: false, ctrlKey: true })).toBe(true);
    expect(isPlainPasteKey({ ...key, key: "◊" })).toBe(true);
    expect(isPlainPasteKey({ ...key, key: "М" })).toBe(true);
    expect(isPlainPasteKey({ ...key, shiftKey: false, key: "v" })).toBe(false);
    // Dvorak: the V position types a period.
    expect(isPlainPasteKey({ ...key, key: ">" })).toBe(false);
  });
});

describe("a message with a pasted text (TON-220)", () => {
  const code = "    if a:\n        b()";
  const submit = (value: string) => resolveComposerSubmitAction({ value, isStreaming: false, hasAttachments: false });

  test("the pasted text keeps the indentation of its first line, also after a command", () => {
    expect(submit(code)).toMatchObject({ type: "submit", text: code });
    expect(submit(`/plan\n\n${code}`)).toMatchObject({ planMode: true, text: code });
    expect(submit(`/side\n\n${code}`)).toEqual({ type: "side", question: code });
    expect(submit(`/plan   fix it\n\n${code}  `)).toMatchObject({ planMode: true, text: `fix it\n\n${code}  ` });
    expect(submit(`/outcomes\n\n${code}`)).toMatchObject({ type: "submit", intent: "outcome_new" });
  });

  test("a paste that opens with a command is told apart from a path or a skill", () => {
    for (const text of ["/plan Fix\nit", "/side why\n?", "/btw why", "/outcomes new x\ny"]) {
      expect(commandEnd(text)).toBeGreaterThan(0);
    }
    for (const text of ["/plans/a.md\nb", "/usr/bin/env", "Fix /plan mode", "/paper x"]) {
      expect(commandEnd(text)).toBe(0);
    }
  });
});
