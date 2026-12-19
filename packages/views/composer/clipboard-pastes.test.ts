import { describe, expect, test } from "bun:test";
import type { TurnAttachment } from "@ton618/core";
import {
  CLIPBOARD_PREVIEW_CHAR_LIMIT,
  LARGE_PASTE_MIN_CHARS,
  LARGE_PASTE_MIN_LINES,
  countPasteLines,
  createClipboardPaste,
  expandClipboardPasteIntoText,
  formatClipboardChipLabel,
  formatClipboardMeta,
  formatClipboardSize,
  formatClipboardTooltip,
  isOnlyPastedFileNames,
  isRawPasteShortcut,
  normalizePastedText,
  serializeComposerTextWithPastes,
  shouldCollapsePastedText,
  sliceClipboardPreview,
} from "./clipboard-pastes";
import {
  resolveComposerPrimaryControl,
  resolveComposerSubmitAction,
} from "./composer-logic";
import { mentionDisplayText, toWireText } from "./mention-tokens";

describe("large-paste threshold & line counting", () => {
  test("short plain-text pastes stay inline", () => {
    expect(shouldCollapsePastedText("")).toBe(false);
    expect(shouldCollapsePastedText("hello world")).toBe(false);
    expect(shouldCollapsePastedText("a\nb\nc\nd")).toBe(false);
    // 4 lines with a single trailing newline (e.g. copied from an editor) is still 4 lines.
    expect(shouldCollapsePastedText("a\nb\nc\nd\n")).toBe(false);
    expect(shouldCollapsePastedText("x".repeat(LARGE_PASTE_MIN_CHARS - 1))).toBe(false);
    // Whitespace-only pastes never collapse into an empty chip.
    expect(shouldCollapsePastedText("\n\n\n\n\n\n")).toBe(false);
    expect(shouldCollapsePastedText(" ".repeat(600))).toBe(false);
  });

  test("multi-line pastes >= 5 lines collapse with accurate line counts", () => {
    const fiveLines = ["one", "two", "three", "four", "five"].join("\n");
    expect(LARGE_PASTE_MIN_LINES).toBe(5);
    expect(shouldCollapsePastedText(fiveLines)).toBe(true);
    expect(countPasteLines(fiveLines)).toBe(5);
    expect(countPasteLines(`${fiveLines}\n`)).toBe(5);
    expect(countPasteLines("a\r\nb\r\nc\r\nd\r\ne")).toBe(5);

    const fortyEightLines = Array.from({ length: 48 }, (_, i) => `line ${i + 1}`).join("\n");
    const paste = createClipboardPaste(fortyEightLines);
    expect(paste.lineCount).toBe(48);
    expect(paste.text).toBe(fortyEightLines);
    expect(formatClipboardChipLabel(paste)).toBe("Clipboard (48 lines)");
  });

  test("single giant minified line >= 500 chars collapses as Clipboard (1 line)", () => {
    const minifiedJson = JSON.stringify({
      items: Array.from({ length: 40 }, (_, i) => ({ id: i, slug: `entry-${i}`, active: true })),
    });
    expect(minifiedJson.length).toBeGreaterThanOrEqual(LARGE_PASTE_MIN_CHARS);
    expect(shouldCollapsePastedText(minifiedJson)).toBe(true);
    expect(shouldCollapsePastedText(`${minifiedJson}\n`)).toBe(true);

    const paste = createClipboardPaste(minifiedJson);
    expect(paste.lineCount).toBe(1);
    expect(paste.charCount).toBe(minifiedJson.length);
    expect(paste.byteSize).toBe(minifiedJson.length);
    expect(formatClipboardChipLabel(paste)).toBe("Clipboard (1 line)");
    expect(formatClipboardMeta(paste)).toMatch(/^1 line · \d+(\.\d+)? KB$/);
    expect(formatClipboardTooltip(paste)).toContain("Clipboard (1 line)");
    expect(formatClipboardTooltip(paste)).toContain("Click to preview");

    // Boundary check: exact 500-char single line collapses.
    const exact500 = "a".repeat(LARGE_PASTE_MIN_CHARS);
    expect(shouldCollapsePastedText(exact500)).toBe(true);
    expect(createClipboardPaste(exact500).lineCount).toBe(1);
  });

  test("normalizes CRLF/CR to LF and formats small vs KB sizes", () => {
    expect(normalizePastedText("a\r\nb\rc\n")).toBe("a\nb\nc\n");
    const small = createClipboardPaste("1\n2\n3\n4\n5");
    expect(formatClipboardSize(small)).toBe("9 chars");
    expect(formatClipboardMeta(small)).toBe("5 lines · 9 chars");

    const large = createClipboardPaste("x".repeat(18_842));
    expect(formatClipboardMeta(large)).toBe("1 line · 18 KB");
  });

  test("caps popover preview display cleanly without mutating full stored text", () => {
    const huge = "z".repeat(CLIPBOARD_PREVIEW_CHAR_LIMIT + 500);
    const paste = createClipboardPaste(huge);
    const preview = sliceClipboardPreview(paste.text);
    expect(preview.truncated).toBe(true);
    expect(preview.text.length).toBe(CLIPBOARD_PREVIEW_CHAR_LIMIT);
    expect(paste.text.length).toBe(CLIPBOARD_PREVIEW_CHAR_LIMIT + 500);

    const short = sliceClipboardPreview("hello\nworld");
    expect(short.truncated).toBe(false);
    expect(short.text).toBe("hello\nworld");
  });
});

describe("serialization, expand-into-input, and shortcuts", () => {
  test("serializes single and multiple clipboard pastes verbatim in order", () => {
    const p1 = createClipboardPaste("  indented line 1\n  line 2\n  line 3\n  line 4\n  line 5");
    const p2 = createClipboardPaste('{"minified":true,"payload":"' + "a".repeat(520) + '"}');

    // Paste-only submission preserves leading indentation verbatim.
    expect(serializeComposerTextWithPastes("", [p1])).toBe(p1.text);
    expect(serializeComposerTextWithPastes("   ", [p1, p2])).toBe(`${p1.text}\n\n${p2.text}`);
    // Typed instruction + multiple pastes preserves order and full text.
    expect(serializeComposerTextWithPastes("Compare these two:", [p1, p2])).toBe(
      `Compare these two:\n\n${p1.text}\n\n${p2.text}`,
    );
    // No pastes returns input unchanged.
    expect(serializeComposerTextWithPastes("plain prompt", [])).toBe("plain prompt");
  });

  test("wire serialization keeps @mentions resolved while leaving pasted text untouched", () => {
    const captain: TurnAttachment = {
      id: "captain:c1",
      kind: "captain",
      name: "ton618",
      ref: "TH-74",
      token: "captain:ton618",
    };
    const typed = `Ask ${mentionDisplayText(captain)} to inspect:`;
    const pasted = createClipboardPaste("email: ops@example.com\n@ton618/ui\nline3\nline4\nline5");
    const wire = serializeComposerTextWithPastes(toWireText(typed, [captain]), [pasted]);
    expect(wire).toBe(
      "Ask @captain:ton618 to inspect:\n\nemail: ops@example.com\n@ton618/ui\nline3\nline4\nline5",
    );
  });

  test("expandClipboardPasteIntoText inserts cleanly at selection or end", () => {
    const snippet = "line1\nline2\nline3\nline4\nline5";
    expect(expandClipboardPasteIntoText("", snippet)).toEqual({
      nextValue: snippet,
      nextCaret: snippet.length,
    });
    expect(expandClipboardPasteIntoText("Explain this:", snippet)).toEqual({
      nextValue: `Explain this:\n${snippet}`,
      nextCaret: "Explain this:\n".length + snippet.length,
    });
    expect(expandClipboardPasteIntoText("Explain this:\n", snippet)).toEqual({
      nextValue: `Explain this:\n${snippet}`,
      nextCaret: "Explain this:\n".length + snippet.length,
    });
    expect(
      expandClipboardPasteIntoText("Before After", snippet, { start: 7, end: 7 }),
    ).toEqual({
      nextValue: `Before ${snippet}\nAfter`,
      nextCaret: 7 + snippet.length,
    });
  });

  test("detects Cmd/Ctrl+Shift+V (including macOS Option+Shift+V without false-matching non-QWERTY layouts)", () => {
    expect(isRawPasteShortcut({ key: "V", metaKey: true, ctrlKey: false, shiftKey: true })).toBe(true);
    expect(isRawPasteShortcut({ key: "v", metaKey: false, ctrlKey: true, shiftKey: true })).toBe(true);
    expect(
      isRawPasteShortcut({ key: "◊", code: "KeyV", metaKey: true, ctrlKey: false, shiftKey: true, altKey: true }),
    ).toBe(true);
    // Dvorak Cmd+Shift+. has physical code KeyV without Alt — must NOT arm raw paste.
    expect(
      isRawPasteShortcut({ key: ".", code: "KeyV", metaKey: true, ctrlKey: false, shiftKey: true, altKey: false }),
    ).toBe(false);
    expect(isRawPasteShortcut({ key: "v", metaKey: true, ctrlKey: false, shiftKey: false })).toBe(false);
    expect(isRawPasteShortcut({ key: "c", metaKey: true, ctrlKey: false, shiftKey: true })).toBe(false);
  });

  test("detects OS-synthesized pasted filename lists (basenames, full paths, and file:// URIs) without blocking real text", () => {
    const files = [{ name: "a.png" }, { name: "b.png" }, { name: "c.png" }, { name: "d.png" }, { name: "e.png" }];
    expect(isOnlyPastedFileNames("a.png\nb.png\nc.png\nd.png\ne.png", files)).toBe(true);
    expect(
      isOnlyPastedFileNames(
        "/home/user/a.png\n/home/user/b.png\n/home/user/c.png\n/home/user/d.png\n/home/user/e.png",
        files,
      ),
    ).toBe(true);
    expect(
      isOnlyPastedFileNames(
        "C:\\Users\\me\\a.png\r\nC:\\Users\\me\\b.png\r\nC:\\Users\\me\\c.png\r\nC:\\Users\\me\\d.png\r\nC:\\Users\\me\\e.png",
        files,
      ),
    ).toBe(true);
    expect(
      isOnlyPastedFileNames(
        "file:///tmp/my%20doc.txt\nfile:///tmp/other.txt",
        [{ name: "my doc.txt" }, { name: "other.txt" }],
      ),
    ).toBe(true);
    expect(isOnlyPastedFileNames("caption", [{ name: "shot.png" }])).toBe(false);
    expect(isOnlyPastedFileNames("See https://cdn.example.com/a.png", [{ name: "a.png" }])).toBe(false);
    expect(isOnlyPastedFileNames("https://cdn.example.com/a.png", [{ name: "a.png" }])).toBe(false);
    expect(isOnlyPastedFileNames("docs/a.png", [{ name: "a.png" }])).toBe(false);
    expect(isOnlyPastedFileNames("a.png\na.png", [{ name: "a.png" }])).toBe(false);
    expect(isOnlyPastedFileNames("a.png\nsome real paragraph", files)).toBe(false);
    expect(isOnlyPastedFileNames("a.png\nb.png", [])).toBe(false);
  });
});

describe("composer submit & primary control with clipboard pastes", () => {
  test("enables submit and steer when textarea is empty but clipboard pastes exist", () => {
    expect(
      resolveComposerPrimaryControl({
        isStreaming: false,
        value: "",
        hasAttachments: false,
        hasClipboardPastes: true,
      }),
    ).toBe("send");

    expect(
      resolveComposerPrimaryControl({
        isStreaming: true,
        value: "",
        hasAttachments: false,
        hasClipboardPastes: true,
      }),
    ).toBe("send");

    expect(
      resolveComposerSubmitAction({
        value: "",
        isStreaming: false,
        hasAttachments: false,
        hasClipboardPastes: true,
      }),
    ).toEqual({ type: "submit", text: "", planMode: false, skills: [] });

    expect(
      resolveComposerSubmitAction({
        value: "",
        isStreaming: true,
        hasAttachments: false,
        hasClipboardPastes: true,
      }),
    ).toEqual({ type: "steer", text: "", planMode: false, skills: [] });
  });

  test("supports /plan, /side, and /outcomes new with clipboard pastes alone", () => {
    expect(
      resolveComposerSubmitAction({
        value: "/plan ",
        isStreaming: false,
        hasAttachments: false,
        hasClipboardPastes: true,
      }),
    ).toEqual({ type: "submit", text: "", planMode: true, skills: [] });

    expect(
      resolveComposerSubmitAction({
        value: "/side ",
        isStreaming: true,
        hasAttachments: false,
        hasClipboardPastes: true,
      }),
    ).toEqual({ type: "side", question: "" });

    expect(
      resolveComposerPrimaryControl({
        isStreaming: true,
        value: "/side ",
        hasAttachments: false,
        hasClipboardPastes: true,
      }),
    ).toBe("send");

    // Bare `/outcomes` opens the Outcomes tab even if a clipboard chip is present.
    expect(
      resolveComposerSubmitAction({
        value: "/outcomes",
        isStreaming: false,
        hasAttachments: false,
        hasClipboardPastes: true,
      }),
    ).toEqual({ type: "outcomes", goal: "" });

    expect(
      resolveComposerSubmitAction({
        value: "/outcomes new",
        isStreaming: false,
        hasAttachments: false,
        hasClipboardPastes: true,
      }),
    ).toEqual({
      type: "submit",
      text: "",
      planMode: false,
      skills: [],
      intent: "outcome_new",
    });
  });
});
