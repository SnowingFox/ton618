import { describe, expect, test } from "bun:test";
import { NO_PASTED, boxOf, messageOf, type Draft } from "@ton618/core";
import { tokenizeComposerText } from "./composer-logic";
import {
  PASTE_ICON_SLOT,
  PASTE_TAIL_SLOT,
  buildPasteDisplay,
  displayToTypedOffset,
  expandPasteInDraft,
  pasteAtDisplayRange,
  reconcilePasteDisplayEdit,
  splitPasteSegments,
  typedToDisplayOffset,
} from "./paste-tokens";

const LINE = "x".repeat(4000);
const LOG = Array.from({ length: 45 }, (_, i) => `line ${i + 1}`).join("\n");
let seq = 0;
const nextId = () => `p-${++seq}`;
const plain = (text: string): Draft => ({ text, pasted: NO_PASTED });

describe("inline clipboard paste tokens (TON-609)", () => {
  test("inserts inline token at exact cursor position and expands in-place on send", () => {
    const start = plain("我们应该是  中的样式吧");
    const { draft, caretAfter } = pasteAtDisplayRange(start, "我们应该是  中的样式吧", [], 6, 6, LINE, nextId);
    const box = boxOf(draft);
    const built = buildPasteDisplay(
      box.typed,
      box.cards.map((c) => ({ ...c, lostOnReload: false })),
    );

    expect(built.tokens).toHaveLength(1);
    const tok = built.tokens[0]!;
    expect(tok.label).toBe("Clipboard 1 · 1 line");
    expect(tok.display.startsWith(PASTE_ICON_SLOT)).toBe(true);
    expect(tok.display.endsWith(PASTE_TAIL_SLOT)).toBe(true);
    expect(built.display).toBe(`我们应该是 ${tok.display} 中的样式吧`);
    expect(caretAfter).toBe(tok.end);
    // Exact in-place expansion on send (never appended out-of-order at the end).
    expect(messageOf(draft).text).toBe(`我们应该是\n\n${LINE}\n\n中的样式吧`);
  });

  test("typing after an inline paste keeps text behind the paste token", () => {
    const base = plain("我们应该是 ");
    const first = pasteAtDisplayRange(base, "我们应该是 ", [], 6, 6, LINE, nextId);
    const box1 = boxOf(first.draft);
    const built1 = buildPasteDisplay(
      box1.typed,
      box1.cards.map((c) => ({ ...c, lostOnReload: false })),
    );

    // User continues typing after the inline pill.
    const nextDisplay = `${built1.display} 中的样式吧`;
    const afterType = reconcilePasteDisplayEdit(
      first.draft,
      built1.display,
      built1.tokens,
      nextDisplay,
      nextDisplay.length,
    );
    expect(messageOf(afterType).text).toBe(`我们应该是\n\n${LINE}\n\n中的样式吧`);

    // User also types in front of the inline pill.
    const box2 = boxOf(afterType);
    const built2 = buildPasteDisplay(
      box2.typed,
      box2.cards.map((c) => ({ ...c, lostOnReload: false })),
    );
    const prepended = `请看：${built2.display}`;
    const afterPrepend = reconcilePasteDisplayEdit(
      afterType,
      built2.display,
      built2.tokens,
      prepended,
      3,
    );
    expect(messageOf(afterPrepend).text).toBe(`请看：我们应该是\n\n${LINE}\n\n中的样式吧`);
  });

  test("pasting over a selection replaces the selection at exact cursor position", () => {
    const base = plain("Compare OLD with new");
    const { draft, caretAfter } = pasteAtDisplayRange(base, base.text, [], 8, 11, LOG, nextId);
    const box = boxOf(draft);
    const built = buildPasteDisplay(
      box.typed,
      box.cards.map((c) => ({ ...c, lostOnReload: false })),
    );
    expect(built.tokens).toHaveLength(1);
    expect(caretAfter).toBe(built.tokens[0]!.end);
    expect(messageOf(draft).text).toBe(`Compare\n\n${LOG}\n\nwith new`);
  });

  test("back-to-back pastes respect cursor before vs after an existing inline pill", () => {
    const first = pasteAtDisplayRange(plain(""), "", [], 0, 0, LINE, nextId);
    const b1 = buildPasteDisplay(
      boxOf(first.draft).typed,
      boxOf(first.draft).cards.map((c) => ({ ...c, lostOnReload: false })),
    );
    // Paste LOG *before* LINE (at display index 0).
    const before = pasteAtDisplayRange(first.draft, b1.display, b1.tokens, 0, 0, LOG, nextId);
    expect(messageOf(before.draft).text).toBe(`${LOG}\n\n${LINE}`);

    // Paste LOG *after* LINE (at display index b1.display.length).
    const after = pasteAtDisplayRange(
      first.draft,
      b1.display,
      b1.tokens,
      b1.display.length,
      b1.display.length,
      LOG,
      nextId,
    );
    expect(messageOf(after.draft).text).toBe(`${LINE}\n\n${LOG}`);
  });

  test("selecting across an inline token removes only the overlapped token", () => {
    const d1 = pasteAtDisplayRange(plain("A  B  C"), "A  B  C", [], 2, 2, LINE, nextId).draft;
    const b1 = buildPasteDisplay(
      boxOf(d1).typed,
      boxOf(d1).cards.map((c) => ({ ...c, lostOnReload: false })),
    );
    const afterB = b1.display.indexOf("  C") + 1;
    const d2 = pasteAtDisplayRange(d1, b1.display, b1.tokens, afterB, afterB, LOG, nextId).draft;
    const b2 = buildPasteDisplay(
      boxOf(d2).typed,
      boxOf(d2).cards.map((c) => ({ ...c, lostOnReload: false })),
    );
    expect(b2.tokens).toHaveLength(2);

    // Delete a range spanning the first token (`[1, b2.tokens[0].end + 1)`).
    const cutStart = 1;
    const cutEnd = b2.tokens[0]!.end + 1;
    const nextDisplay = `${b2.display.slice(0, cutStart)}${b2.display.slice(cutEnd)}`;
    const updated = reconcilePasteDisplayEdit(d2, b2.display, b2.tokens, nextDisplay, cutStart);
    expect(boxOf(updated).cards).toHaveLength(1);
    expect(boxOf(updated).cards[0]!.text).toBe(LOG);
    expect(messageOf(updated).text).toBe(`AB\n\n${LOG}\n\nC`);
  });

  test("expandPasteInDraft expands token back into plain text at its exact place", () => {
    const d1 = pasteAtDisplayRange(plain("Start  End"), "Start  End", [], 6, 6, LOG, nextId).draft;
    const id = d1.pasted[0]!.id;
    const { draft, caretAfter } = expandPasteInDraft(d1, id);
    expect(draft.pasted).toHaveLength(0);
    expect(draft.text).toBe(`Start\n\n${LOG}\n\nEnd`);
    expect(draft.text.slice(0, caretAfter)).toBe(`Start\n\n${LOG}`);
  });

  test("offset mapping and splitPasteSegments ignore literal typed Clipboard words", () => {
    const base = plain("Clipboard 1 is here: ");
    const { draft } = pasteAtDisplayRange(base, base.text, [], base.text.length, base.text.length, LINE, nextId);
    const box = boxOf(draft);
    const built = buildPasteDisplay(
      box.typed,
      box.cards.map((c) => ({ ...c, lostOnReload: false })),
    );
    expect(typedToDisplayOffset(built.tokens, 5, "after")).toBe(5);
    expect(typedToDisplayOffset(built.tokens, base.text.length, "before")).toBe(base.text.length);
    expect(typedToDisplayOffset(built.tokens, base.text.length, "after")).toBe(built.display.length);
    expect(displayToTypedOffset(built.tokens, built.display.length)).toBe(base.text.length);

    const segs = splitPasteSegments(tokenizeComposerText(built.display, new Set()), built.tokens);
    expect(segs.map((s) => s.kind)).toEqual(["text", "paste"]);
    expect(segs[0]!.text).toBe("Clipboard 1 is here: ");
    expect(segs[1]!.kind === "paste" && segs[1]!.label).toBe("Clipboard 1 · 1 line");
  });

  test("re-pasting the same text restores a lost inline token in place", () => {
    const base = plain("Check ");
    const { draft } = pasteAtDisplayRange(base, base.text, [], 6, 6, LINE, nextId);
    // Simulate a lost paste reloaded from storage (with matching fingerprint).
    const lostDraft: Draft = {
      text: "Check [not kept]",
      pasted: [{ id: draft.pasted[0]!.id, start: 6, length: 10, lost: `${LINE.length}:${(() => {
        let h = 0;
        for (let i = 0; i < LINE.length; i += 1) h = (Math.imul(h, 31) + LINE.charCodeAt(i)) | 0;
        return h;
      })()}` }],
    };
    const b = buildPasteDisplay(
      boxOf(lostDraft).typed,
      boxOf(lostDraft).cards.map((c) => ({ ...c, lostOnReload: false })),
    );
    expect(b.tokens[0]!.label).toBe("Clipboard 1 · Not kept");

    const restored = pasteAtDisplayRange(lostDraft, b.display, b.tokens, b.display.length, b.display.length, LINE, nextId);
    expect(boxOf(restored.draft).cards[0]!.lost).toBeUndefined();
    expect(boxOf(restored.draft).cards[0]!.text).toBe(LINE);
  });
});
