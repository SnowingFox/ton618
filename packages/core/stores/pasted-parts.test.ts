import assert from "node:assert/strict";
import { describe, it } from "node:test";
import {
  boxOf,
  cardsBehind,
  isIncomplete,
  joinMessages,
  mapTyped,
  messageOf,
  movePasted,
  pasteInDraft,
  pastedAsText,
  putInFront,
  removePasted,
  storable,
  trimBlankLines,
  typeInDraft,
  withoutSent,
  type Draft,
} from "./pasted-parts";

const P = "    at a()\n\n    at b()";
const Q = "x\ny\nz";
const typed = (text: string): Draft => ({ text, pasted: [] });
const boxText = (draft: Draft) => boxOf(draft).typed;
const cardTexts = (draft: Draft) => boxOf(draft).cards.map((card) => card.text);
/** `text` typed, then `pasted` at its end. */
const withPaste = (text: string, pasted: string) => pasteInDraft(typed(text), text.length, pasted);

describe("a draft with pasted parts (TON-220)", () => {
  it("holds the whole text in the order it was written; the box shows only what was typed", () => {
    const draft = pasteInDraft(typed("before after"), 7, P);
    assert.equal(draft.text, `before ${P}after`);
    assert.equal(boxText(draft), "before after");
    assert.deepEqual(cardTexts(draft), [P]);
    assert.equal(messageOf(draft).text, `before\n\n${P}\n\nafter`);
  });

  it("text typed where a card sits goes in front of it, text behind a card stays behind", () => {
    let draft = withPaste("", P);
    draft = typeInDraft(draft, "/plan fix");
    assert.equal(messageOf(draft).text, `/plan fix\n\n${P}`);
    draft = typeInDraft(pasteInDraft(typed("A\n\nB"), 1, P), "A!\n\nB");
    draft = typeInDraft(draft, "A!\n\nB!");
    assert.equal(messageOf(draft).text, `A!\n\n${P}\n\nB!`);
    draft = typeInDraft(draft, "");
    assert.deepEqual([boxText(draft), cardTexts(draft)], ["", [P]]);
  });

  it("an edit of the whole text keeps the marks where they belong", () => {
    const draft = withPaste("fix", P);
    const at = (text: string) => boxOf({ text, pasted: movePasted(draft, text) });
    assert.deepEqual([at(`/plan ${draft.text}`).typed, at(`/plan ${draft.text}`).cards[0]?.text], ["/plan fix", P]);
    assert.deepEqual([at(`${draft.text} more`).typed, at(`${draft.text} more`).cards[0]?.text], ["fix more", P]);
    const cut = withPaste("fix", `${P}\n\n`);
    assert.equal(boxOf({ text: `fix${P} @x `, pasted: movePasted(cut, `fix${P} @x `) }).cards[0]?.text, P);
    assert.deepEqual(movePasted(draft, "new"), []);
  });

  it("sends the pasted text unchanged; only blank lines around the message are dropped", () => {
    assert.equal(messageOf(withPaste("", `\n  \n${P}\n \n`)).text, P);
    assert.equal(messageOf(withPaste("why? ", `\n${P}\n`)).text, `why?\n\n\n${P}`);
    assert.equal(messageOf(pasteInDraft(withPaste("", P), 0, Q)).text, `${P}\n\n${Q}`);
    assert.equal(trimBlankLines("\n \n  a\n\n b \n\n"), "  a\n\n b ");
  });

  it("a card can be removed, or shown as text at its place", () => {
    const draft = pasteInDraft(pasteInDraft(typed("A\n\nB"), 1, P), 4, Q);
    const [first, second] = draft.pasted;
    assert.equal(messageOf(removePasted(draft, first!.id)).text, `A\n\nB\n\n${Q}`);
    const shown = pastedAsText(draft, first!.id);
    assert.deepEqual([boxText(shown), cardTexts(shown)], [`A\n\n${P}\n\nB`, [Q]]);
    assert.equal(messageOf(pastedAsText(shown, second!.id)).text, messageOf(draft).text);
  });

  it("a message that comes back goes in front, every paste behind its own question", () => {
    const back = putInFront(withPaste("A", P), withPaste("B", Q));
    assert.equal(messageOf(back).text, `A\n\n${P}\n\nB\n\n${Q}`);
    assert.equal(boxText(back), "A\n\nB");
    const cardFirst = pasteInDraft(typed("B"), 0, Q);
    assert.equal(messageOf(putInFront(withPaste("A", P), cardFirst)).text, `A\n\n${P}\n\n${Q}\n\nB`);
    assert.equal(boxText(putInFront(withPaste("", P), typed("B"))), "B");
    assert.equal(boxText(putInFront(typed("A"), withPaste("", Q))), "A");
    // Into an empty composer it comes back exactly as it was.
    assert.deepEqual(putInFront(withPaste("/plan /plan.md ", P), typed("")).text, `/plan /plan.md ${P}`);
  });

  it("typed text can be rewritten in several places without moving a card", () => {
    const draft = pasteInDraft(typed("ask @a and @b"), 6, P);
    const wire = mapTyped(draft, (t) => t.replace(/@/g, "@captain:"));
    assert.equal(messageOf(wire).text, `ask @captain:a\n\n${P}\n\nand @captain:b`);
  });

  it("a command added to or taken from the typed text leaves the pasted text alone", () => {
    const plan = (t: string) => `/plan ${t.trimStart()}`;
    const noPlan = (t: string) => t.replace(/^\s*\/plan(?:\s+|$)/, "");
    const planned = mapTyped(withPaste("", P), plan);
    assert.deepEqual([planned.text, cardTexts(planned)], [`/plan ${P}`, [P]]);
    const bare = mapTyped(planned, noPlan);
    assert.deepEqual([bare.text, cardTexts(bare)], [P, [P]]);
  });

  it("a command cut from the front never takes a pasted slash along", () => {
    const path = "/Users/a\n/Users/b";
    const planned = messageOf(mapTyped(withPaste("", path), () => "/plan "));
    const sent = { text: path, pasted: movePasted(planned, path, 0) };
    assert.deepEqual(cardTexts(sent), [path]);
  });

  it("cards can be moved behind a command that opens the text box", () => {
    const draft = cardsBehind(pasteInDraft(typed("/plan fix"), 0, P), 5);
    assert.equal(messageOf(draft).text, `/plan\n\n${P}\n\nfix`);
  });

  it("the caret says where text was typed when the texts alone do not", () => {
    const draft = pasteInDraft(typed("what is it"), 0, P);
    assert.equal(messageOf(typeInDraft(draft, "why what is it", 4)).text, `why\n\n${P}\n\nwhat is it`);
    assert.equal(messageOf(typeInDraft(draft, "wwhat is it", 2)).text, `${P}\n\nwwhat is it`);
    const plan = pasteInDraft(typed("/plan /usr/bin/x fails"), 6, P);
    assert.equal(messageOf(typeInDraft(plan, "/usr/bin/x fails", 0)).text, `${P}\n\n/usr/bin/x fails`);
  });

  it("typed lines keep their indentation beside a card, words on its line do not", () => {
    const draft = pasteInDraft(typed("    if a:\n        b() then"), 21, P);
    assert.equal(messageOf(draft).text, `    if a:\n        b()\n\n${P}\n\nthen`);
    const two = pasteInDraft(withPaste("", P), 0, Q);
    assert.equal(messageOf(pastedAsText(two, two.pasted[0]!.id)).text, messageOf(two).text);
  });

  it("a sent draft leaves what was written meanwhile", () => {
    const sent = withPaste("first", P);
    assert.deepEqual(withoutSent(sent, sent), { text: "", pasted: [] });
    const now = pasteInDraft(typeInDraft(sent, "first and more"), 14, Q);
    assert.equal(messageOf(withoutSent(now, sent)).text, `and more\n\n${Q}`);
    assert.equal(withoutSent(typed("changed"), sent).text, "changed");
    // The sent text itself was changed: it stays whole, never half a word of it.
    assert.equal(withoutSent(typed("firstly this"), typed("first")).text, "firstly this");
  });

  it("messages joined into one keep their order, their text and their marks", () => {
    const sent = [messageOf(withPaste("A", P)), { text: " " }, messageOf(withPaste("", Q)), { text: "B" }];
    const joined = joinMessages(sent);
    assert.deepEqual(putInFront(joined, putInFront(joined, typed("C"))), putInFront(joined, typed("C")));
    assert.equal(joined.text, `A\n\n${P}\n\n${Q}\n\nB`);
    assert.deepEqual(cardTexts(joined), [P, Q]);
    assert.equal(boxText(putInFront(joined, typed("C"))), "A\n\nB\n\nC");
  });

  it("what does not fit into storage is marked as missing, never left out silently", () => {
    const drafts = [withPaste("old", "o".repeat(60)), typed("typed"), withPaste("new", "n".repeat(60))];
    const [old, plain, last] = storable(drafts, 100);
    assert.deepEqual([old?.text, Boolean(old?.pasted[0]?.lost)], ["old[A pasted text of 60 characters was not kept]", true]);
    assert.equal(boxText(old!), "old");
    assert.deepEqual([plain?.text, last], ["typed", drafts[2]]);
    assert.equal(isIncomplete(old?.pasted), true);
    assert.equal(isIncomplete(last?.pasted), false);
    // What was typed is kept, however long it is.
    const long = typed("t".repeat(200));
    assert.deepEqual(storable([long], 100), [long]);
    // Stored again, moved and edited it still says so.
    assert.deepEqual(storable([old!], 100), [old]);
    assert.equal(isIncomplete(typeInDraft(old!, "old question").pasted), true);
    assert.equal(isIncomplete(putInFront(old!, typed("B")).pasted), true);
    assert.equal(isIncomplete(movePasted(old!, `/plan ${old!.text}`)), true);
  });

  it("without a card the first line keeps its indentation too", () => {
    const shown = pastedAsText(withPaste("", P), withPaste("", P).pasted[0]!.id);
    assert.equal(messageOf({ ...shown, pasted: [] }).text, P);
    assert.equal(messageOf(typed("\n hi \n")).text, " hi");
  });

  it("another text of the same length does not take the place of a missing one", () => {
    const [gone] = storable([withPaste("A", `${P}\n`)], 5);
    assert.equal(isIncomplete(pasteInDraft(gone!, 1, "z".repeat(P.length + 1)).pasted), true);
    // Queued without its last newline, and pasted again with it.
    const [queued] = storable([messageOf(withPaste("A", `${P}\n`))], 5);
    assert.equal(isIncomplete(pasteInDraft(queued!, 1, `${P}\n`).pasted), false);
  });

  it("the missing text pasted again takes its place; another text does not", () => {
    const [gone] = storable([pasteInDraft(typed("A\n\nB"), 1, P)], 5);
    const other = pasteInDraft(gone!, 4, Q);
    assert.equal(isIncomplete(other.pasted), true);
    const again = pasteInDraft(gone!, 4, P);
    assert.equal(isIncomplete(again.pasted), false);
    assert.equal(messageOf(again).text, `A\n\n${P}\n\nB`);
  });
});
