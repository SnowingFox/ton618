import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { keyEventsForChord, keyForChar, parseKeyChord } from "./keys";

describe("parseKeyChord", () => {
  it("maps named keys", () => {
    assert.deepEqual(parseKeyChord("Enter").spec, { key: "Enter", code: "Enter", keyCode: 13, text: "\r" });
    assert.equal(parseKeyChord("tab").spec.key, "Tab");
    assert.equal(parseKeyChord("esc").spec.key, "Escape");
    assert.equal(parseKeyChord("ArrowDown").spec.keyCode, 40);
    assert.equal(parseKeyChord("down").spec.key, "ArrowDown");
    assert.equal(parseKeyChord("PageDown").spec.keyCode, 34);
    assert.equal(parseKeyChord("F5").spec.code, "F5");
    assert.equal(parseKeyChord("F5").spec.keyCode, 116);
    assert.equal(parseKeyChord("Space").spec.text, " ");
  });

  it("maps characters on a US layout, adding Shift where needed", () => {
    assert.deepEqual(parseKeyChord("a"), {
      modifiers: [],
      modifierBits: 0,
      spec: { key: "a", code: "KeyA", keyCode: 65, text: "a" },
    });
    const upper = parseKeyChord("A");
    assert.deepEqual(upper.modifiers, ["shift"]);
    assert.equal(upper.modifierBits, 8);
    assert.equal(upper.spec.text, "A");
    const bang = parseKeyChord("!");
    assert.equal(bang.spec.code, "Digit1");
    assert.deepEqual(bang.modifiers, ["shift"]);
    assert.equal(parseKeyChord("/").spec.code, "Slash");
    assert.equal(parseKeyChord("7").spec.code, "Digit7");
    assert.equal(keyForChar("é"), undefined);
  });

  it("parses chords and literal plus", () => {
    const selectAll = parseKeyChord("Control+a");
    assert.deepEqual(selectAll.modifiers, ["ctrl"]);
    assert.equal(selectAll.modifierBits, 2);
    assert.equal(selectAll.spec.text, undefined, "shortcuts do not type text");

    const multi = parseKeyChord("Meta+Shift+K");
    assert.deepEqual(multi.modifiers, ["meta", "shift"]);
    assert.equal(multi.modifierBits, 12);
    assert.equal(multi.spec.code, "KeyK");

    assert.equal(parseKeyChord("cmd+enter").modifierBits, 4);
    assert.equal(parseKeyChord("+").spec.key, "+");
    const shiftPlus = parseKeyChord("Shift++");
    assert.equal(shiftPlus.spec.key, "+");
    assert.deepEqual(shiftPlus.modifiers, ["shift"]);
    assert.equal(parseKeyChord("Shift").spec.key, "Shift");
  });

  it("rejects unknown keys and modifiers", () => {
    assert.throws(() => parseKeyChord(""), /key is required/);
    assert.throws(() => parseKeyChord("Hyper+a"), /unknown modifier "Hyper"/);
    assert.throws(() => parseKeyChord("Banana"), /unknown key "Banana"/);
  });
});

describe("keyEventsForChord", () => {
  it("presses modifiers around the key, releasing in reverse", () => {
    const events = keyEventsForChord(parseKeyChord("Control+Shift+Tab"), "linux");
    assert.deepEqual(
      events.map((e) => [e.type, e.key, e.modifiers]),
      [
        ["rawKeyDown", "Control", 2],
        ["rawKeyDown", "Shift", 10],
        ["rawKeyDown", "Tab", 10],
        ["keyUp", "Tab", 10],
        ["keyUp", "Shift", 2],
        ["keyUp", "Control", 0],
      ],
    );
  });

  it("types text for printable keys and Enter", () => {
    const [down, up] = keyEventsForChord(parseKeyChord("Enter"), "linux");
    assert.equal(down?.type, "keyDown");
    assert.equal(down?.text, "\r");
    assert.equal(up?.type, "keyUp");
    assert.equal(up?.text, undefined);
  });

  it("adds the macOS editing command for Meta+A only on darwin", () => {
    const mac = keyEventsForChord(parseKeyChord("Meta+a"), "darwin");
    assert.deepEqual(mac.find((e) => e.key === "a" && e.type !== "keyUp")?.commands, ["selectAll"]);
    const linux = keyEventsForChord(parseKeyChord("Meta+a"), "linux");
    assert.equal(linux.find((e) => e.key === "a")?.commands, undefined);
  });
});
