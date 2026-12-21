import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { AUDIENCE_OPTIONS, DeviceAudienceRows, nextAudience } from "./device-audience-controls";
import { isImeEnter, shareDialogAfterRevision } from "./device-settings-model";

describe("Device settings keyboard and dialog rules (TH-2784)", () => {
  test("Enter that confirms an IME composition never saves the device name", () => {
    expect(isImeEnter({ nativeEvent: { isComposing: true }, keyCode: 13 })).toBe(true);
    // Safari reports the composing Enter as keyCode 229 without isComposing.
    expect(isImeEnter({ nativeEvent: { isComposing: false }, keyCode: 229 })).toBe(true);
    expect(isImeEnter({ nativeEvent: { isComposing: false }, keyCode: 13 })).toBe(false);
    expect(isImeEnter({})).toBe(false);
  });

  test("arrow keys move the audience selection in both directions and wrap", () => {
    expect(AUDIENCE_OPTIONS).toEqual(["shared", "selected"]);
    expect(nextAudience("shared", "ArrowDown")).toBe("selected");
    expect(nextAudience("shared", "ArrowRight")).toBe("selected");
    expect(nextAudience("selected", "ArrowUp")).toBe("shared");
    expect(nextAudience("selected", "ArrowLeft")).toBe("shared");
    expect(nextAudience("selected", "ArrowDown")).toBe("shared");
    expect(nextAudience("shared", "ArrowUp")).toBe("selected");
    expect(nextAudience("shared", "Tab")).toBeNull();
    expect(nextAudience("shared", "Enter")).toBeNull();
  });

  test("the audience radio group has a single tab stop on the checked option", () => {
    const html = renderToStaticMarkup(
      <DeviceAudienceRows value={{ access: "shared" }} onChange={() => undefined} />,
    );
    const radios = [...html.matchAll(/<button[^>]*role="radio"[^>]*>/g)].map((m) => m[0]);
    expect(radios).toHaveLength(2);
    expect(radios[0]).toContain('aria-checked="true"');
    expect(radios[0]).toContain('tabindex="0"');
    expect(radios[1]).toContain('aria-checked="false"');
    expect(radios[1]).toContain('tabindex="-1"');
  });

  test("a live sharing revision closes a pending Share confirmation only", () => {
    expect(shareDialogAfterRevision("share")).toBeNull();
    expect(shareDialogAfterRevision("remove")).toBe("remove");
    expect(shareDialogAfterRevision("key")).toBe("key");
    expect(shareDialogAfterRevision(null)).toBeNull();
  });
});
