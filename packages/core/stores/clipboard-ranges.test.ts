import assert from "node:assert/strict";
import { test } from "node:test";
import { clipboardRanges, editedClipboardRanges, withClipboardRanges } from "./clipboard-ranges";
import { messageOf, pasteInDraft } from "./pasted-parts";

const sample = "  <div>🌌</div>\n".repeat(1200);
const draft = pasteInDraft({ text: "问题", pasted: [] }, 2, sample);
const sent = messageOf(pasteInDraft(draft, 2, sample));
const markers = withClipboardRanges(sent.text, sent.pasted);

test("a persisted turn restores repeated clipboard ranges in order, without copying any text", () => {
  const history = JSON.parse(JSON.stringify(markers));
  assert.ok(!JSON.stringify(history).includes("<div>"));
  const read = clipboardRanges(sent.text, history);
  assert.deepEqual(
    read.map(({ start, length }) => [start, length]),
    sent.pasted.map(({ start, length }) => [start, length]),
  );
  assert.equal(clipboardRanges(sent.text).length, 0);
  assert.equal(clipboardRanges("new" + sent.text, markers).length, 0);
  assert.equal(clipboardRanges(sent.text, [{ ...markers[0]!, ref: "{" }]).length, 0);
});

test("editing prose moves the exact ranges, editing a paste reveals only that one", () => {
  const edited = sent.text.replace("问题", "see this");
  const moved = editedClipboardRanges(sent.text, edited, markers);
  assert.equal(clipboardRanges(edited, moved).length, 2);
  const changed = edited.replace("div", "p");
  const kept = clipboardRanges(changed, editedClipboardRanges(edited, changed, moved));
  assert.equal(kept.length, 1);
  assert.equal(changed.slice(kept[0]!.start), sample.trimEnd());
});
