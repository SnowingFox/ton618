import { expect, test } from "bun:test";
import { clipboardRanges, editedClipboardRanges, withClipboardRanges } from "./clipboard-ranges";
import { messageOf, pasteInDraft } from "./pasted-parts";

const sample = "  <div>🌌</div>\n".repeat(1200);
const draft = pasteInDraft({ text: "问题", pasted: [] }, 2, sample);
const sent = messageOf(pasteInDraft(draft, 2, sample));
const markers = withClipboardRanges(sent.text, sent.pasted);

test("a persisted turn restores repeated clipboard ranges in order, without copying any text", () => {
  const history = JSON.parse(JSON.stringify(markers));
  expect(JSON.stringify(history)).not.toContain("<div>");
  const read = clipboardRanges(sent.text, history);
  expect(read.map(({ start, length }) => [start, length])).toEqual(sent.pasted.map(({ start, length }) => [start, length]));
  expect(clipboardRanges(sent.text)).toHaveLength(0);
  expect(clipboardRanges("new" + sent.text, markers)).toHaveLength(0);
  expect(clipboardRanges(sent.text, [{ ...markers[0]!, ref: "{" }])).toHaveLength(0);
});

test("editing prose moves the exact ranges, editing a paste reveals only that one", () => {
  const edited = sent.text.replace("问题", "see this");
  const moved = editedClipboardRanges(sent.text, edited, markers);
  expect(clipboardRanges(edited, moved)).toHaveLength(2);
  const changed = edited.replace("div", "p");
  const kept = clipboardRanges(changed, editedClipboardRanges(edited, changed, moved));
  expect(kept).toHaveLength(1);
  expect(changed.slice(kept[0]!.start)).toBe(sample.trimEnd());
});
