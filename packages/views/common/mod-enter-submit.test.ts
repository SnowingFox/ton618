import { describe, expect, test } from "bun:test";
import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import type * as React from "react";
import { submitOnModEnter } from "./mod-enter-submit";

function keyDown(init: Partial<KeyboardEvent> & { composing?: boolean }) {
  let submits = 0;
  let prevented = false;
  const event = {
    key: init.key ?? "Enter",
    metaKey: init.metaKey ?? false,
    ctrlKey: init.ctrlKey ?? false,
    repeat: init.repeat ?? false,
    nativeEvent: { isComposing: init.composing ?? false },
    preventDefault: () => { prevented = true; },
    currentTarget: { requestSubmit: () => { submits++; } },
  } as unknown as React.KeyboardEvent<HTMLFormElement>;
  submitOnModEnter(event);
  return { submits, prevented };
}

describe("⌘↵ submits a dialog form from any field (TON-333 L1)", () => {
  test("⌘↵ and Ctrl+↵ submit once", () => {
    expect(keyDown({ metaKey: true })).toEqual({ submits: 1, prevented: true });
    expect(keyDown({ ctrlKey: true })).toEqual({ submits: 1, prevented: true });
  });

  test("plain Enter, other keys, held repeats and IME composition are left alone", () => {
    expect(keyDown({})).toEqual({ submits: 0, prevented: false });
    expect(keyDown({ key: "a", metaKey: true })).toEqual({ submits: 0, prevented: false });
    expect(keyDown({ metaKey: true, repeat: true })).toEqual({ submits: 0, prevented: false });
    expect(keyDown({ metaKey: true, composing: true })).toEqual({ submits: 0, prevented: false });
  });

  // Base UI portals dialog content, so static markup of these dialogs is empty; check the source.
  for (const file of ["../captains/captain-dialog.tsx", "../shell/create-workspace-dialog.tsx"]) {
    test(`${file.split("/").pop()} handles ⌘↵ on the <form>, not on a single field`, () => {
      const source = readFileSync(resolve(import.meta.dir, file), "utf8");
      expect(source).toMatch(/<form\b[^>]*onKeyDown=\{submitOnModEnter\}/);
      // The Description textarea no longer submits on its own (no double submit with the form).
      expect(source).not.toMatch(/e\.key === "Enter" && \(e\.metaKey \|\| e\.ctrlKey\)/);
    });
  }
});
