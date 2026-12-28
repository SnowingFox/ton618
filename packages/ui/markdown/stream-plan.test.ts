import { describe, expect, test } from "bun:test";
import { HOLD_MS, StreamPlan } from "./stream-plan";

/* TON-389: how long text waits, and that all of it comes out. Time is an argument here. */

const LIVE = { streaming: true, paced: true, selected: false };

function stream(deltas: string[], every: number, step = 10) {
  const plan = new StreamPlan("", true);
  const seen: { at: number; ready: string }[] = [];
  let content = "";
  for (let at = 0; at <= deltas.length * every; at += step) {
    if (at % every === 0 && at / every < deltas.length) content += deltas[at / every];
    plan.update(content, LIVE, at);
    seen.push({ at, ready: content.slice(0, plan.ready) });
  }
  return { plan, content, seen, shownAt: (text: string) => seen.find((s) => s.ready.includes(text))?.at ?? Infinity };
}

describe("the deadline of held text", () => {
  test("counts from the first held character; later ones never start it again", () => {
    const letters = "Supercalifragilistic".split("");
    expect(stream(["Hello ", ...letters], 100).shownAt("Sup")).toBeLessThanOrEqual(100 + HOLD_MS + 20);
    const code = stream(["Run `", ..."bun test packages".split("")], 60);
    expect(code.shownAt("`bun")).toBeLessThanOrEqual(HOLD_MS + 80);
  });

  test("a path, Thai, Chinese, and Chinese with typographic punctuation show with every delta", () => {
    for (const deltas of [
      ["packages/", "views/", "thread/", "fixtures/", "captain-", "requests"],
      ["ระบบ", "จะ", "บันทึก", "ข้อความ"],
      ["导入", "功能", "现在", "可以"],
      ["界面优化——", "去盒化……", "“扁平树”", "已完成。"],
    ]) {
      const { seen } = stream(["Text: ", ...deltas], 100);
      let content = "Text: ";
      deltas.forEach((delta, i) => {
        content += delta;
        expect(seen.find((s) => s.at === (i + 1) * 100)!.ready).toBe(content);
      });
    }
  });

  test("CJK bursts split into smooth fine pieces instead of jumping in large chunks (TON-607)", () => {
    const plan = new StreamPlan("", true);
    const burst = "文件树和右侧面板现在采用无边框扁平列表，文字与图标都更克制。";
    plan.update(burst, LIVE, 0);
    // Visual width is ~2x character count, so a 30-char Chinese burst spreads across multiple smooth pieces.
    expect(plan.ready).toBe(burst.length);
    expect(plan.pieces.length).toBeGreaterThanOrEqual(4);
    for (let i = 1; i < plan.pieces.length; i += 1) {
      const span = plan.pieces[i]!.start - plan.pieces[i - 1]!.start;
      expect(span).toBeLessThanOrEqual(10);
    }
  });

  test("a marker with nothing behind it stays hidden and asks for no more steps", () => {
    const { plan } = stream(["Hello.\n\n- "], 1000);
    expect(plan.ready).toBe("Hello.".length);
  });
});

describe("pieces", () => {
  test("a word that is still coming keeps its piece while it grows", () => {
    const plan = new StreamPlan("", true);
    plan.update("Hello wor", LIVE, 0);
    const word = plan.pieces.at(-1)!;
    expect(plan.length).toBe("Hello wor".length);
    expect(word.start).toBe(plan.ready);
    plan.update("Hello world and", LIVE, 30);
    expect(plan.pieces).toContain(word);
  });

  test("they go once they have faded in, unless the reader has a selection there", () => {
    const plan = new StreamPlan("", true);
    plan.update("Done.", { ...LIVE, streaming: false }, 0);
    for (const piece of plan.pieces) piece.begun = 0;
    plan.update("Done.", { ...LIVE, streaming: false, selected: true }, 2000);
    expect(plan.pieces.length).toBe(1);
    plan.update("Done.", { ...LIVE, streaming: false }, 2000);
    expect(plan.pieces).toEqual([]);
  });

  test("the end of the stream lets everything out at once", () => {
    const plan = new StreamPlan("", true);
    plan.update("See [the gui", LIVE, 0);
    expect(plan.ready).toBe("See".length);
    plan.update("See [the gui", { ...LIVE, streaming: false }, 5);
    expect(plan.ready).toBe("See [the gui".length);
    expect(plan.heldUntil).toBeNull();
  });
});
