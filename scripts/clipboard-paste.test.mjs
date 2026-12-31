import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import { hasChromium } from "./chat-motion-browser.mjs";
import { LINE, LOG, launchPasteBrowser, until } from "./clipboard-paste-browser.mjs";

// TON-220 in a real browser: the real composer, send hooks, queue and new-thread palette with real
// paste events. HTTP is mocked, and the clipboard is the headless browser's own.

const more = (from, to) => Array.from({ length: to - from + 1 }, (_, i) => `line${from + i}`).join("\n");
// 40 lines each, the shortest paste that becomes a card.
const P = `    head\nline2\n\n${more(4, 40)}`;
const Q = `another\n${more(2, 40)}`;
const HUGE = "x".repeat(1_200_000);

let app;
beforeAll(async () => {
  app = await launchPasteBrowser();
}, 180_000);
afterAll(async () => {
  await app?.close();
});

const onPage = (body, options) => async () => {
  const t = await app.open(options);
  try {
    await body(t);
  } finally {
    await t.context.close();
  }
};
const settle = () => Bun.sleep(250);
const card = (t, name) => t.page.getByRole("button", { name });
const preview = (t) => t.page.locator('[data-slot="pasted-preview"]').first();
const EXPAND_INTO_TEXT = "Expand into text";
/** Strip inline clipboard token placeholders from a textarea value to inspect the typed text alone. */
const typedOf = async (box) => (await box.inputValue()).replace(/\u2007\u2007[^\u202f]*\u202f/g, "");
/** Accessible labels of the inline clipboard paste pills in order. */
const said = async (t) => t.chips.evaluateAll((els) => els.map((el) => el.getAttribute("aria-label") || ""));
/** Remove an inline paste pill via its preview popover (no floating Remove button outside). */
async function removeChip(t, chip) {
  await chip.click();
  await preview(t).getByRole("button", { name: "Remove" }).click();
}

async function expectClipboardInk(ref, color) {
  const ink = await ref.evaluate((el) => {
    const style = getComputedStyle(el);
    return [style.color, style.textDecorationColor, getComputedStyle(el.querySelector("svg")).stroke,
      style.textDecorationLine, style.backgroundColor];
  });
  expect(ink).toEqual([color, color, color, "underline", "rgba(0, 0, 0, 0)"]);
}

describe.skipIf(!hasChromium())("large pastes in the composer (TON-220, TON-609)", () => {
  test("render inline at cursor position; the message expands in-place in exact order", onPage(async (t) => {
    await t.paste(t.box, "two\nlines");
    expect(await t.box.inputValue()).toBe("two\nlines");
    await t.box.fill("Why does this fail?");
    await t.paste(t.box, LINE);
    await t.paste(t.box, P);
    expect(await typedOf(t.box)).toBe("Why does this fail?");
    expect(await said(t)).toEqual(["Clipboard 1 · 1 line", "Clipboard 2 · 40 lines"]);
    // Inline pills sit inside the editor (zero cards above the input, zero floating Put into the text button).
    expect(await t.page.getByRole("button", { name: /Put into the text/i }).count()).toBe(0);
    await t.send();
    await until(() => t.posts.turns.length === 1);
    expect(t.posts.turns[0].message).toBe(`Why does this fail?\n\n${LINE}\n\n${P}`);
    expect([await t.box.inputValue(), await t.chips.count()]).toEqual(["", 0]);
    expect(t.seen.filter((s) => s.includes("line4") || s.includes("xxxx"))).toEqual([]);

    // Pasting inline between surrounding text: `我们应该是 [Clipboard 1] 中的样式吧` expands IN-PLACE.
    await t.box.fill("我们应该是 ");
    await t.paste(t.box, LINE);
    await t.page.keyboard.type(" 中的样式吧");
    await t.send();
    await until(() => t.posts.turns.length === 2);
    expect(t.posts.turns[1].message).toBe(`我们应该是\n\n${LINE}\n\n中的样式吧`);

    // Backspace right after an inline token deletes the atomic token in one keypress; Cmd+Z restores it.
    await t.box.fill("hello ");
    await t.paste(t.box, P);
    expect(await t.chips.count()).toBe(1);
    await t.page.keyboard.press("Backspace");
    expect([await t.box.inputValue(), await t.chips.count()]).toEqual(["hello ", 0]);
    await t.page.keyboard.press("ControlOrMeta+z");
    expect([await typedOf(t.box), await t.chips.count()]).toEqual(["hello ", 1]);
    await t.box.fill("");

    // Typed after a paste, a leading /plan still counts as a plan command.
    await t.paste(t.box, P);
    await t.page.keyboard.type("/plan fix this");
    await t.send();
    await until(() => t.posts.turns.length === 3);
    expect(t.posts.turns[2]).toMatchObject({ planMode: true, message: `${P}\n\nfix this` });

    // Pasted in front of a typed command, or right behind it: the command still counts.
    for (const at of [0, 5]) {
      await t.box.fill(at ? "/plan" : "/plan fix");
      await t.box.evaluate((el, pos) => el.setSelectionRange(pos, pos), at);
      await t.paste(t.box, P);
      if (at) {
        await t.page.keyboard.press("Enter");
      }
      await t.send();
      await until(() => t.posts.turns.length === 4);
      expect(t.posts.turns.pop()).toMatchObject({ planMode: true, message: at ? P : `${P}\n\nfix` });
    }

    // Expanded into text, a paste in front of a command goes behind it as well.
    await t.box.fill("/plan fix");
    await t.box.evaluate((el) => el.setSelectionRange(0, 0));
    await t.paste(t.box, P);
    await card(t, /^Clipboard 1 · 40 lines/).click();
    await preview(t).getByRole("button", { name: EXPAND_INTO_TEXT }).click();
    await until(async () => (await t.box.inputValue()) === `/plan\n\n${P}\n\nfix`);
    await until(() => t.box.evaluate((el) => document.activeElement === el));

    // Pasted in the middle of the text: there it stays.
    await t.box.fill("Compare\n\nwith the last run");
    await t.box.evaluate((el) => el.setSelectionRange(7, 7));
    await t.paste(t.box, P);
    await t.send();
    await until(() => t.posts.turns.length === 4);
    expect(t.posts.turns[3].message).toBe(`Compare\n\n${P}\n\nwith the last run`);
  }), 20_000);

  test("undo a removed paste without changing the surrounding text", onPage(async (t) => {
    await t.box.fill("问题");
    await t.paste(t.box, P);
    await removeChip(t, t.chips.first());
    await t.box.focus();
    await t.page.keyboard.press("ControlOrMeta+z");
    expect(await t.chips.count()).toBe(1);
    expect(await typedOf(t.box)).toBe("问题");
  }), 20_000);

  test("equal pastes stay distinct as neutral inline pills, and the sent bubble only reveals them on demand", onPage(async (t) => {
    await t.box.fill("Compare 两份");
    await t.paste(t.box, P);
    await t.paste(t.box, P);
    expect(await said(t)).toEqual(["Clipboard 1 · 40 lines", "Clipboard 2 · 40 lines"]);
    // Inline composer pill is neutral (no olive underline, has soft secondary background fill).
    const pillStyle = await t.page.locator('[data-slot="composer-card"] [data-token-kind="paste"]').first().evaluate((el) => {
      const s = getComputedStyle(el);
      return { decoration: s.textDecorationLine, bg: s.backgroundColor };
    });
    expect(pillStyle.decoration).toBe("none");
    expect(pillStyle.bg).not.toBe("rgba(0, 0, 0, 0)");

    const gold = "rgb(136, 97, 0)";
    const yellow = "rgb(255, 243, 107)";
    const release = t.hold("turns");
    await t.send();
    const bubble = t.page.locator('[data-slot="user-message"]').last();
    await bubble.waitFor();
    const refs = bubble.locator('[data-slot="clipboard-reference"]');
    expect(await refs.allInnerTexts()).toEqual(["Clipboard 1 · 40 lines", "Clipboard 2 · 40 lines"]);
    expect(await bubble.locator('[data-slot="pasted-card"]').count()).toBe(0);
    await expectClipboardInk(refs.first(), gold);
    // The personal chat variant uses the same renderer inside a blue data-mine bubble.
    await bubble.evaluate((el) => { el.dataset.mine = "true"; });
    await expectClipboardInk(refs.first(), yellow);
    expect(await bubble.textContent()).not.toContain("line4");
    release();
    await until(() => t.posts.turns.length === 1);
    expect(t.posts.turns[0].message).toBe(`Compare 两份\n\n${P}\n\n${P}`);
    expect(JSON.stringify(t.posts.turns[0].attachments)).not.toContain("line4");
    await refs.last().click();
    expect(await t.page.locator('[data-slot="pasted-preview"] pre').first().textContent()).toBe(P);
  }), 20_000);

  test("preview, expand into text, remove, and send a token alone", onPage(async (t) => {
    await t.paste(t.box, LOG);
    await t.paste(t.box, LINE);
    await card(t, /^Clipboard 1 · 48 lines/).click();
    expect(await preview(t).locator("pre").innerText()).toBe(LOG);
    await preview(t).getByRole("button", { name: EXPAND_INTO_TEXT }).click();
    await until(async () => (await typedOf(t.box)) === LOG);
    await until(() => t.box.evaluate((el) => document.activeElement === el));
    await removeChip(t, card(t, /^Clipboard 1 · 1 line/));
    expect(await t.chips.count()).toBe(0);
    await t.box.fill("");
    await t.paste(t.box, `\n \n${P}\n`);
    await card(t, "Send message").click();
    await until(() => t.posts.turns.length === 1);
    expect(t.posts.turns[0].message).toBe(P);
  }), 20_000);

  test("pasting over a selection replaces with an inline token (undoable); commands, mentions and Shift stay text", onPage(async (t) => {
    await t.box.focus();
    await t.page.keyboard.type("old draft");
    await t.page.keyboard.press("ControlOrMeta+A");
    await t.paste(t.box, P);
    expect([await typedOf(t.box), await t.chips.count()]).toEqual(["", 1]);
    await t.page.keyboard.press("ControlOrMeta+Z");
    expect([await t.box.inputValue(), await t.chips.count()]).toEqual(["old draft", 0]);
    for (const text of [`/plan Fix it\n${P}`, `Ask @\u2007ton618\n${P}`]) {
      await t.box.fill("");
      await t.paste(t.box, text);
      expect(await t.box.inputValue()).toBe(text);
    }
    // Headless Chromium runs no paste command for this shortcut, so both events are sent here.
    const prevented = await t.box.evaluate((el, text) => {
      el.dispatchEvent(new KeyboardEvent("keydown", { key: "V", code: "KeyV", metaKey: true, shiftKey: true, bubbles: true }));
      const data = new DataTransfer();
      data.setData("text/plain", text);
      const event = new ClipboardEvent("paste", { clipboardData: data, bubbles: true, cancelable: true });
      el.dispatchEvent(event);
      return event.defaultPrevented;
    }, P);
    expect([prevented, await t.chips.count()]).toEqual([false, 0]);
  }), 20_000);

  test("a skill or a mention beside or inside a card goes along; Escape keeps the quote", onPage(async (t) => {
    await until(() => t.seen.some((s) => s.includes("/skills")));
    await t.page.evaluate(() => window.pasteFixture.mention());
    await t.box.press("ControlOrMeta+End");
    await t.paste(t.box, `Use /paper for this\n${P}`);
    await t.reload();
    const chip = t.page.locator('[data-slot="composer-card"] [data-mention-kind="captain"]');
    expect(await chip.count()).toBe(1);
    expect(await chip.evaluate((el) => getComputedStyle(el).textDecorationLine)).toBe("none");
    expect(await chip.evaluate((el) => getComputedStyle(el).backgroundColor)).not.toBe("rgba(0, 0, 0, 0)");
    await t.page.evaluate(() => window.pasteFixture.quote());
    await t.box.focus();
    await t.page.keyboard.press("Escape");
    await t.send();
    await until(() => t.posts.turns.length === 1);
    expect(t.posts.turns[0].message).toBe(`ask @captain:ton618 about this\n\nUse /paper for this\n${P}`);
    expect(t.posts.turns[0].attachments.filter((a) => a.kind !== "clipboard").map((a) => a.id).sort()).toEqual(["captain:c1", "skill:paper"]);
    expect(t.posts.turns[0].replyTo.turnId).toBe("turn-0");
  }), 20_000);

  test("a draft survives a reload; one too large to store refuses to be sent short", onPage(async (a) => {
    await a.box.fill("/plan fix");
    await a.paste(a.box, P);
    await a.reload();
    expect([await typedOf(a.box), await a.chips.count()]).toEqual(["/plan fix", 1]);

    await a.box.fill("summarize this");
    await a.paste(a.box, P);
    await a.paste(a.box, HUGE);
    expect((await said(a)).at(-1)).toBe("Clipboard 2 · 1 line · Lost on reload");
    // Another tab and a reload say what is missing, and nothing they do changes this tab.
    const b = await a.tab();
    expect(await typedOf(b.box)).toBe("summarize this");
    expect(await said(b)).toEqual(["Clipboard 1 · 40 lines", "Clipboard 2 · Not kept. Paste it again"]);
    await b.send();
    await b.page.getByText("A pasted text was not kept").waitFor();
    expect(a.posts.turns).toEqual([]);
    await b.paste(b.box, HUGE);
    await b.send();
    await until(() => a.posts.turns.length === 1);
    expect(a.posts.turns[0].message).toBe(`summarize this\n\n${P}\n\n${HUGE}`);
    expect(await a.chips.count()).toBe(2);
    await a.send();
    await until(() => a.posts.turns.length === 2);
    expect(a.posts.turns[1].message === a.posts.turns[0].message).toBe(true);
  }), 25_000);

  test("two cards that do not fit into storage together: the one that is lost says so at once", onPage(async (a) => {
    await a.box.fill("compare");
    for (const text of ["a", "b"]) await a.paste(a.box, text.repeat(600_000));
    await until(async () => (await a.chips.count()) === 2);
    const first = "Clipboard 1 · 1 line";
    expect(await said(a)).toEqual([first, "Clipboard 2 · 1 line · Lost on reload"]);
    // Without the first token there is room for the second.
    await removeChip(a, a.chips.first());
    expect(await said(a)).toEqual([first]);
    await a.box.press("End");
    await a.paste(a.box, "a".repeat(600_000));
    await until(async () => (await a.chips.count()) === 2);
    const before = await said(a);
    await a.reload();
    const lost = (texts, words) => texts.map((s) => s.includes(words));
    expect(lost(await said(a), "Not kept")).toEqual(lost(before, "Lost on reload"));
  }), 25_000);

  test("a draft the browser refuses to save says so, and no other tab offers the half of it", onPage(async (a) => {
    const notice = (t) => t.page.getByText("This draft can't be saved in this browser");
    await a.box.fill("Please summarize this log");
    await a.reload();
    expect([await a.box.inputValue(), await notice(a).count()]).toEqual(["Please summarize this log", 0]);
    // The browser's storage is full, but for less than the paste needs.
    await a.page.evaluate(() => {
      try {
        for (let n = 0; ; n += 1) localStorage.setItem(`other-${n}`, "x".repeat(100_000));
      } catch {
        // full
      }
    });
    await a.paste(a.box, "z".repeat(150_000));
    await notice(a).waitFor();
    const b = await a.tab();
    expect([await b.box.inputValue(), await b.chips.count(), await notice(b).count()]).toEqual(["", 0, 0]);
    // This tab still has all of it. Once the draft fits again, it is saved again.
    expect([await typedOf(a.box), await a.chips.count()]).toEqual(["Please summarize this log", 1]);
    await removeChip(a, a.chips.first());
    await notice(a).waitFor({ state: "detached" });
    await a.reload();
    expect(await a.box.inputValue()).toBe("Please summarize this log");
    await a.box.press("End"); // a reload leaves the caret in front
    await a.paste(a.box, "z".repeat(150_000));
    await notice(a).waitFor();
    await a.send();
    await until(() => a.posts.turns.length === 1);
    expect(a.posts.turns[0].message).toBe(`Please summarize this log\n\n${"z".repeat(150_000)}`);
    expect(await notice(a).count()).toBe(0);
  }), 25_000);

  test("a refused draft takes nothing away from the saved draft of another thread", onPage(async (t) => {
    const saved = () => t.page.evaluate(() => {
      const { draftsByThread } = JSON.parse(localStorage.getItem("ton618.person:u-1:ton618.composer")).state;
      return ["th-1", "th-2"].map((id) => draftsByThread[id]?.length);
    });
    await t.box.fill("first");
    await t.paste(t.box, "a".repeat(500_000));
    await until(async () => (await t.chips.count()) === 1);
    expect(await saved()).toEqual([500_005, undefined]);
    await t.show({ threadId: "th-2" });
    await t.box.fill("second");
    await t.page.evaluate(() => {
      try {
        for (let n = 0; ; n += 1) localStorage.setItem(`other-${n}`, "x".repeat(50_000));
      } catch {
        // full
      }
    });
    // Over the common limit: the new token says so, and only it is missing.
    await t.paste(t.box, "b".repeat(800_000));
    await until(async () => (await t.chips.count()) === 1);
    expect(await said(t)).toEqual(["Clipboard 1 · 1 line · Lost on reload"]);
    expect((await saved())[0]).toBe(500_005);
    // Within it, but the browser has no room.
    await removeChip(t, t.chips.first());
    await t.paste(t.box, "b".repeat(300_000));
    await t.page.getByText("This draft can't be saved in this browser").waitFor();
    expect(await saved()).toEqual([500_005, undefined]);
    // The other thread's token does not say that it would be lost.
    await t.show({ threadId: "th-1" });
    expect(await said(t)).toEqual(["Clipboard 1 · 1 line"]);
  }), 25_000);

  test("a browser that blocks its storage: the composer says that nothing is saved", onPage(async (t) => {
    const notice = t.page.getByText("This draft can't be saved in this browser");
    await t.page.addInitScript(() => {
      Object.defineProperty(window, "localStorage", {
        configurable: true,
        get: () => { throw new DOMException("blocked", "SecurityError"); },
      });
    });
    await t.reload();
    expect(await notice.count()).toBe(0);
    await t.box.fill("Why does this fail?");
    await t.paste(t.box, P);
    await notice.waitFor();
    await t.send();
    await until(() => t.posts.turns.length === 1);
    expect(t.posts.turns[0].message).toBe(`Why does this fail?\n\n${P}`);
    // Nothing is written, so there is nothing to say.
    await t.box.fill("x");
    await notice.waitFor();
    await t.box.fill("");
    await notice.waitFor({ state: "detached" });
  }), 25_000);

  test("the new-thread palette takes a paste, and keeps what is written while it starts", onPage(async (t) => {
    const palette = t.page.locator('[data-slot="new-thread-palette"]');
    const input = palette.locator("textarea");
    const cards = palette.locator('[data-slot="pasted-card"]');
    const release = t.hold("threads");
    await t.page.evaluate(() => window.pasteFixture.openPalette());
    await input.fill("first");
    await t.paste(input, P);
    await t.page.keyboard.press("Enter");
    await until(() => t.posts.threads.length === 1);
    await t.page.keyboard.type(" and more");
    await t.paste(input, Q);
    expect(await cards.count()).toBe(2);
    release();
    await palette.waitFor({ state: "detached" });
    await t.page.evaluate(() => window.pasteFixture.openPalette());
    expect([await typedOf(input), await cards.count()]).toEqual(["and more", 1]);
    await t.page.keyboard.press("Enter");
    await until(() => t.posts.threads.length === 2);
    expect(t.posts.threads.map((x) => x.initialMessage)).toEqual([`first\n\n${P}`, `and more\n\n${Q}`]);
  }), 20_000);

  test("text typed in front of an inline paste stays in front of it", onPage(async (t) => {
    await t.box.fill("what is it");
    await t.box.evaluate((el) => el.setSelectionRange(0, 0));
    await t.paste(t.box, P);
    // Move caret back in front of the inline pill (ArrowLeft steps over the whole pill).
    await t.page.keyboard.press("ArrowLeft");
    await t.page.keyboard.type("why ");
    await t.send();
    await until(() => t.posts.turns.length === 1);
    expect(t.posts.turns[0].message).toBe(`why\n\n${P}\n\nwhat is it`);
  }), 20_000);

  test("copy/cut, select-all replace + undo, partial edits, and renumbering preserve full paste payloads (TON-609)", onPage(async (t) => {
    // H1: select all, cut, paste, send carries the real 40-line payload (never the Clipboard label).
    await t.box.fill("Before ");
    await t.paste(t.box, P);
    await t.page.keyboard.type(" after");
    await t.page.keyboard.press("ControlOrMeta+a");
    await t.page.keyboard.press("ControlOrMeta+x");
    await t.page.keyboard.press("ControlOrMeta+v");
    await t.send();
    await until(() => t.posts.turns.length === 1);
    expect(t.posts.turns[0].message).toContain(P);
    expect(t.posts.turns[0].message).toContain("Before");
    expect(t.posts.turns[0].message).toContain("after");
    expect(t.posts.turns[0].message).not.toContain("Clipboard");

    // H2: select all, type X, Cmd/Ctrl+Z restores the working inline pill and full payload.
    await t.box.fill("Before ");
    await t.paste(t.box, P);
    await t.page.keyboard.type(" after");
    await t.page.keyboard.press("ControlOrMeta+a");
    await t.page.keyboard.type("X");
    await t.page.keyboard.press("ControlOrMeta+z");
    expect(await t.chips.count()).toBe(1);
    await t.send();
    await until(() => t.posts.turns.length === 2);
    expect(t.posts.turns[1].message).toBe(`Before\n\n${P}\n\nafter`);

    // H3: Shift+Left once after a pill then typing `!`, or Alt+Backspace, never leaks label fragments.
    await t.box.fill("Before ");
    await t.paste(t.box, P);
    await t.page.keyboard.press("Shift+ArrowLeft");
    await t.page.keyboard.type("!");
    expect([await t.chips.count(), await t.box.inputValue()]).toEqual([0, "Before !"]);
    await t.box.fill("Before ");
    await t.paste(t.box, P);
    await t.page.keyboard.press("Alt+Backspace");
    expect([await t.chips.count(), await t.box.inputValue()]).toEqual([0, "Before "]);

    // M1: deleting the first of two pills keeps the caret before the renumbered second pill.
    await t.box.fill("a ");
    await t.paste(t.box, P);
    const firstEnd = (await t.box.inputValue()).length;
    await t.paste(t.box, Q);
    await t.page.keyboard.type(" b");
    await t.box.evaluate((el, end) => el.setSelectionRange(2, end), firstEnd);
    await t.page.keyboard.press("Backspace");
    await t.page.keyboard.type("x");
    await t.send();
    await until(() => t.posts.turns.length === 3);
    expect(t.posts.turns[2].message).toBe(`a x\n\n${Q}\n\nb`);
  }), 25_000);

  test("native historyUndo/Redo and account switches never leak labels or prior reader pastes (TON-609 H2/H4/M4)", onPage(async (t) => {
    // H2: browser-native execCommand("undo") / redo after select-all replace or delete.
    await t.box.fill("Before ");
    await t.paste(t.box, P);
    await t.page.keyboard.type(" after");
    await t.page.keyboard.press("ControlOrMeta+a");
    await t.page.keyboard.type("X");
    await t.box.evaluate(() => { document.execCommand("undo"); });
    await until(async () => (await t.chips.count()) === 1);
    await t.send();
    await until(() => t.posts.turns.length === 1);
    expect(t.posts.turns[0].message).toBe(`Before\n\n${P}\n\nafter`);
    expect(t.posts.turns[0].message).not.toContain("Clipboard");

    await t.box.fill("Before ");
    await t.paste(t.box, P);
    await t.page.keyboard.type(" after");
    await t.page.keyboard.press("ControlOrMeta+a");
    await t.page.keyboard.press("Backspace");
    expect(await t.box.inputValue()).toBe("");
    await t.box.evaluate(() => { document.execCommand("undo"); });
    await until(async () => (await t.chips.count()) === 1);
    await t.send();
    await until(() => t.posts.turns.length === 2);
    expect(t.posts.turns[1].message).toBe(`Before\n\n${P}\n\nafter`);

    // H5: undoing a paste then replacing/deleting the draft still recovers the prior sentence.
    const prior = "Keep our complete draft";
    await t.box.fill(prior);
    await t.paste(t.box, P);
    await t.page.keyboard.press("ControlOrMeta+z");
    await until(async () => (await t.box.inputValue()) === prior);
    expect(await t.chips.count()).toBe(0);
    await t.page.keyboard.press("ControlOrMeta+a");
    await t.page.keyboard.press("Backspace");
    expect(await t.box.inputValue()).toBe("");
    await t.page.keyboard.press("ControlOrMeta+z");
    await until(async () => (await t.box.inputValue()) === prior);
    await t.box.fill("");

    // H4: removing the sole pill then switching account clears undo/redo history.
    await t.paste(t.box, P);
    await t.page.keyboard.press("Backspace");
    expect(await t.box.inputValue()).toBe("");
    await t.page.evaluate(() => window.pasteFixture.signIn("u-2"));
    await t.page.waitForTimeout(100);
    await t.box.focus();
    await t.page.keyboard.press("ControlOrMeta+z");
    await t.page.waitForTimeout(100);
    expect([await t.chips.count(), await t.box.inputValue()]).toEqual([0, ""]);

    // M4: missing (lost) paste survives copy/cut/paste, short paste, and plain paste over selection.
    const huge = "x".repeat(1_200_000);
    await t.box.fill("before ");
    await t.paste(t.box, huge);
    await t.reload();
    await t.chips.first().waitFor();
    await t.box.focus();
    await t.page.keyboard.press("ControlOrMeta+a");
    await t.page.keyboard.press("ControlOrMeta+x");
    await t.page.keyboard.press("ControlOrMeta+v");
    await t.send();
    await t.page.waitForTimeout(150);
    expect(t.posts.turns).toHaveLength(2);

    const notKept = await t.box.inputValue();
    await t.page.keyboard.press("ControlOrMeta+a");
    await t.paste(t.box, "small");
    expect([await t.chips.count(), await t.box.inputValue()]).toEqual([1, notKept]);
    await t.page.keyboard.press("ControlOrMeta+a");
    await t.box.evaluate((el, text) => {
      el.dispatchEvent(new KeyboardEvent("keydown", { bubbles: true, ctrlKey: true, shiftKey: true, key: "V", code: "KeyV" }));
      const data = new DataTransfer();
      data.setData("text/plain", text);
      el.dispatchEvent(new ClipboardEvent("paste", { clipboardData: data, cancelable: true, bubbles: true }));
    }, P);
    expect([await t.chips.count(), await t.box.inputValue()]).toEqual([1, notKept]);
  }), 25_000);

  test("390px: inline pill and preview stay on screen, as compact references", onPage(async (t) => {
    await t.paste(t.box, LINE);
    await t.paste(t.box, LOG);
    for (const chip of await t.chips.all()) {
      const box = await chip.boundingBox();
      expect(box.height).toBeLessThanOrEqual(24);
      expect(box.x + box.width).toBeLessThanOrEqual(390);
    }
    await card(t, /^Clipboard 1 · 1 line/).click();
    const shown = await preview(t).boundingBox();
    expect(shown.x).toBeGreaterThanOrEqual(0);
    expect(shown.x + shown.width).toBeLessThanOrEqual(390);
    expect(shown.y).toBeGreaterThanOrEqual(0);
    expect(await t.page.evaluate(() => document.documentElement.scrollWidth)).toBe(390);
  }, { width: 390, height: 844 }), 20_000);
});

describe.skipIf(!hasChromium())("a message with a large paste that comes back (TON-220)", () => {
  for (const [label, text, kind] of [
    ["a message", "check", "turns"],
    ["a refused /plan", "/plan check", "turns"],
    ["a /side question", "/side check", "side-threads"],
  ]) {
    test(`${label} is in its draft again, also after the view closed`, onPage(async (t) => {
      const release = t.hold(kind, 409, kind === "turns" ? "plan_needs_idle" : "unavailable");
      await t.box.fill(text);
      await t.paste(t.box, P);
      await t.send();
      await until(() => t.posts[kind].length === 1);
      await t.show({ threadId: "th-2" });
      release();
      await settle();
      expect([await t.box.inputValue(), await t.chips.count()]).toEqual(["", 0]);
      await t.show({ threadId: "th-1" });
      expect([await typedOf(t.box), await t.chips.count()]).toEqual([text, 1]);
      await t.send();
      await until(() => t.posts[kind].length === 2);
      expect(t.posts[kind][1].message).toBe(t.posts[kind][0].message);
    }), 20_000);
  }

  test("a /plan sent while the agent works is a plan, and a refused one keeps its card, trailing spaces included", onPage(async (t) => {
    await t.show({ running: true });
    const release = t.hold("turns", 409, "plan_needs_idle");
    await t.box.fill("/plan fix");
    await t.paste(t.box, `${P}  `);
    await t.send();
    await until(() => t.posts.turns.length === 1);
    expect(t.posts.turns[0]).toMatchObject({ planMode: true, message: `fix\n\n${P}  ` });
    expect(t.posts.steer).toEqual([]);
    release();
    await until(async () => (await typedOf(t.box)) === "/plan fix");
    expect(await t.chips.count()).toBe(1);
  }), 20_000);

  test("goes in front of what was typed meanwhile, whatever its size", onPage(async (t) => {
    for (const [n, size] of [[1, 5], [3, 100_001]]) {
      const text = size === 5 ? P : "p".repeat(size);
      const release = t.hold("turns", 503, "unavailable");
      await t.box.fill("question A");
      await t.paste(t.box, text);
      await t.send();
      await until(() => t.posts.turns.length === n);
      await t.box.fill("question B");
      await t.paste(t.box, Q);
      release();
      await until(async () => (await typedOf(t.box)) === "question A\n\nquestion B");
      await t.send();
      await until(() => t.posts.turns.length === n + 1);
      expect(t.posts.turns[n].message === `question A\n\n${text}\n\nquestion B\n\n${Q}`).toBe(true);
    }
  }), 20_000);

  test("nothing comes back after sign-out", onPage(async (t) => {
    const release = t.hold("turns", 503, "unavailable");
    await t.page.evaluate(() => window.pasteFixture.signIn("u-1"));
    await t.box.fill("secret");
    await t.paste(t.box, P);
    await t.send();
    await until(() => t.posts.turns.length === 1);
    await t.page.evaluate(() => window.pasteFixture.signOut());
    release();
    await settle();
    expect([await t.box.inputValue(), await t.chips.count()]).toEqual(["", 0]);
    expect(await t.page.evaluate(() => JSON.stringify(localStorage).includes("secret"))).toBe(false);
  }), 20_000);

  test("queued messages: Edit, a failed Send now, and one whose text was too large to keep", onPage(async (t) => {
    await t.page.evaluate(() => (location.hash = "running"));
    await t.reload();
    const edit = t.page.locator('[data-slot="steer-queue-row"]:not([data-leaving]) [data-slot="steer-edit"]:enabled');
    for (const [question, text] of [["A", P], ["B", P]]) {
      await t.box.fill(question);
      await t.paste(t.box, text);
      await t.send();
    }
    await until(async () => (await edit.count()) === 2);
    await edit.last().click();
    await until(async () => (await typedOf(t.box)) === "B");
    await until(async () => (await edit.count()) === 1);
    await edit.first().click();
    await until(async () => (await typedOf(t.box)) === "A\n\nB");
    expect(await t.chips.count()).toBe(2);

    // Held here because the turn is somebody else's, sent together, failed, and sent again.
    t.answer("steer", 409, "turn_owner_only");
    await t.send();
    await until(() => t.posts.steer.length === 3);
    await settle();
    await t.box.fill("C");
    await t.paste(t.box, Q);
    await t.send();
    await until(async () => (await t.page.locator('[data-slot="steer-queue-row"]:not([data-leaving])').count()) === 2);
    t.answer("turns", 503, "unavailable");
    await card(t, "Send now").first().click();
    await until(async () => (await typedOf(t.box)) === "A\n\nB\n\nC");
    const whole = `A\n\n${P}\n\nB\n\n${P}\n\nC\n\n${Q}`;
    expect(t.posts.turns[0].message).toBe(whole);
    await t.send();
    await until(() => t.posts.steer.length === 4);
    expect(t.posts.steer[3].text).toBe(whole);

    await t.box.fill("look at this");
    await t.paste(t.box, HUGE);
    await t.send();
    await until(() => t.posts.steer.length === 5);
    await until(async () => (await edit.count()) === 2);
    await t.reload();
    const row = t.page.locator('[data-slot="steer-queue-row"]').last();
    await row.waitFor();
    expect(await row.innerText()).toContain("[A pasted text of 1,200,000 characters was not kept]");
    // The agent still gets the whole message: it must not be taken back from the server.
    for (const [action, off] of [["edit", true], ["send-now", true], ["remove", false]]) {
      expect([action, await row.locator(`[data-slot="steer-${action}"]`).isDisabled()]).toEqual([action, off]);
    }
  }), 30_000);

  test("a steer refused after the person left waits in its thread", onPage(async (t) => {
    await t.show({ running: true });
    const release = t.hold("steer", 409, "no_active_turn");
    await t.box.fill("check");
    await t.paste(t.box, P);
    await t.send();
    await until(() => t.posts.steer.length === 1);
    await t.show({ threadId: "th-2" });
    release();
    await settle();
    await t.show({ threadId: "th-1" });
    await card(t, "Edit queued message").click();
    await until(async () => (await typedOf(t.box)) === "check");
    expect([await t.chips.count(), t.posts.turns]).toEqual([1, []]);
  }), 20_000);
});

/** The caret as the browser draws it, measured in a copy of the text box. */
const caretOf = (box) => box.evaluate((el) => {
  const copy = document.createElement("div");
  const style = getComputedStyle(el);
  for (const name of ["fontFamily", "fontSize", "fontWeight", "lineHeight", "letterSpacing", "padding", "overflowWrap", "tabSize"]) copy.style[name] = style[name];
  Object.assign(copy.style, { position: "absolute", top: 0, visibility: "hidden", boxSizing: "border-box", whiteSpace: "pre-wrap", width: `${el.clientWidth}px` });
  const mark = document.createElement("span");
  mark.textContent = "|";
  copy.append(el.value.slice(0, el.selectionStart), mark);
  document.body.append(copy);
  const top = mark.offsetTop - el.scrollTop;
  const inView = top >= 0 && top + mark.offsetHeight <= el.clientHeight;
  copy.remove();
  return { at: el.selectionStart, inView, focused: document.activeElement === el, height: el.clientHeight, scrolls: el.scrollHeight > el.clientHeight };
});

describe.skipIf(!hasChromium())("a paste goes into the text box (TON-494, TON-609)", () => {
  test("a draft saved with a shorter card keeps it", onPage(async (t) => {
    await t.box.fill("why");
    await t.page.evaluate((text) => {
      const key = "ton618.person:u-1:ton618.composer";
      const saved = JSON.parse(localStorage.getItem(key));
      saved.state.draftsByThread["th-1"] = `why${text}`;
      saved.state.pastedByThread = { "th-1": [{ id: "old", start: 3, length: text.length }] };
      localStorage.setItem(key, JSON.stringify(saved));
    }, more(1, 5));
    await t.reload();
    expect([await typedOf(t.box), await said(t)]).toEqual(["why", ["Clipboard 1 · 5 lines"]]);
    await t.send();
    await until(() => t.posts.turns.length === 1);
    expect(t.posts.turns[0].message).toBe(`why\n\n${more(1, 5)}`);
    const sent = t.page.locator('[data-slot="user-message"] [data-slot="clipboard-reference"]');
    expect(await sent.allInnerTexts()).toEqual(["Clipboard 1 · 5 lines"]);
  }), 20_000);

  for (const [name, size, tallest] of [["desktop", { width: 1280, height: 800 }, 240], ["phone", { width: 390, height: 844 }, 144]]) {
    test(`${name}: 5 and 39 lines stand at the cursor, the box scrolls inside and the page stays`, onPage(async (t) => {
      for (const n of [5, 39]) {
        await t.box.fill("before after");
        await t.box.evaluate((el) => el.setSelectionRange(6, 6));
        await t.paste(t.box, more(1, n));
        expect([await t.box.inputValue(), await t.chips.count()]).toEqual([`before${more(1, n)} after`, 0]);
        await settle();
        const caret = await caretOf(t.box);
        expect(caret).toMatchObject({ at: 6 + more(1, n).length, inView: true, focused: true, scrolls: n === 39 });
        expect(caret.height).toBeLessThanOrEqual(tallest);
        expect(await t.page.evaluate(() => [scrollY, document.documentElement.scrollHeight - innerHeight])).toEqual([0, 0]);
        await t.page.keyboard.press("ControlOrMeta+z");
        expect(await t.box.inputValue()).toBe("before after");
      }
    }, size), 20_000);

    test(`${name}: 40 lines become an inline token, and Expand into text restores them at their exact place`, onPage(async (t) => {
      await t.box.fill("before\n\nafter");
      await t.box.evaluate((el) => el.setSelectionRange(6, 6));
      await t.paste(t.box, more(1, 40));
      expect([await typedOf(t.box), await said(t)]).toEqual(["before\n\nafter", ["Clipboard 1 · 40 lines"]]);
      await t.chips.first().click();
      await preview(t).getByRole("button", { name: EXPAND_INTO_TEXT }).click();
      await until(async () => (await t.box.inputValue()) === `before\n\n${more(1, 40)}\n\nafter`);
      await settle();
      expect(await t.chips.count()).toBe(0);
      expect(await caretOf(t.box)).toMatchObject({ focused: true });
      await t.page.keyboard.press("ControlOrMeta+z");
      expect([await typedOf(t.box), await said(t)]).toEqual(["before\n\nafter", ["Clipboard 1 · 40 lines"]]);
    }, size), 20_000);

    test(`${name}: the new-thread palette does the same`, onPage(async (t) => {
      const palette = t.page.locator('[data-slot="new-thread-palette"]');
      const input = palette.locator("textarea");
      await t.page.evaluate(() => window.pasteFixture.openPalette());
      await t.paste(input, more(1, 39));
      expect([await input.inputValue(), await palette.locator('[data-slot="pasted-card"]').count()]).toEqual([more(1, 39), 0]);
      expect(await caretOf(input)).toMatchObject({ inView: true, focused: true });
      await input.fill("why");
      await t.paste(input, more(1, 60));
      await palette.locator('[data-slot="pasted-card"]').first().click();
      await preview(t).getByRole("button", { name: EXPAND_INTO_TEXT }).click();
      await until(async () => (await input.inputValue()) === `why\n\n${more(1, 60)}`);
      await settle();
      expect(await caretOf(input)).toMatchObject({ inView: true, focused: true });
    }, size), 20_000);
  }
});
