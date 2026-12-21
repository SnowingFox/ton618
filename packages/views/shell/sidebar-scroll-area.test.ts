import { describe, expect, test } from "bun:test";
import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import {
  SidebarScrollArea,
  applySidebarScrollFade,
  calculateSidebarScrollFade,
  SIDEBAR_SCROLL_FADE_RAMP_PX,
} from "./sidebar-scroll-area";

function styleTarget() {
  const values = new Map<string, string>();
  return {
    style: { setProperty: (name: string, value: string) => values.set(name, value) },
    values,
  };
}

describe("sidebar scroll fade", () => {
  test("the native scroll viewport hides its scrollbar and accepts keyboard focus", () => {
    const markup = renderToStaticMarkup(createElement(SidebarScrollArea, { children: "Projects" }));
    const viewport = markup.match(/<div[^>]*data-slot="sidebar-scroll-viewport"[^>]*>/)?.[0];
    expect(viewport).toContain("no-scrollbar");
    expect(viewport).toContain("overflow-y-auto");
    expect(viewport).toContain('tabindex="0"');
  });

  test("keeps both fades off when content fits", () => {
    expect(
      calculateSidebarScrollFade({ scrollTop: 0, scrollHeight: 400, clientHeight: 400 }),
    ).toEqual({ topOpacity: 0, bottomOpacity: 0, overflowing: false });
  });

  test("starts crisp at the top and fades the remaining content", () => {
    expect(
      calculateSidebarScrollFade({ scrollTop: 0, scrollHeight: 1000, clientHeight: 400 }),
    ).toEqual({ topOpacity: 0, bottomOpacity: 1, overflowing: true });
  });

  test("uses a fixed pixel ramp in the middle", () => {
    const state = calculateSidebarScrollFade({
      scrollTop: SIDEBAR_SCROLL_FADE_RAMP_PX / 2,
      scrollHeight: 1000,
      clientHeight: 400,
    });
    expect(state.topOpacity).toBe(0.5);
    expect(state.bottomOpacity).toBe(1);
  });

  test("turns the bottom fade fully off at the bottom while preserving the top fade", () => {
    expect(
      calculateSidebarScrollFade({ scrollTop: 600, scrollHeight: 1000, clientHeight: 400 }),
    ).toEqual({ topOpacity: 1, bottomOpacity: 0, overflowing: true });
  });

  test("responds to content growth and writes CSS variables without a render", () => {
    const target = styleTarget();
    const viewport = { scrollTop: 0, scrollHeight: 400, clientHeight: 400, ...target };
    applySidebarScrollFade(viewport, target);
    expect(target.values.get("--sidebar-scroll-top-opacity")).toBe("0");
    expect(target.values.get("--sidebar-scroll-bottom-opacity")).toBe("0");

    viewport.scrollHeight = 900;
    viewport.clientHeight = 400;
    viewport.scrollTop = 12;
    applySidebarScrollFade(viewport, target);
    expect(target.values.get("--sidebar-scroll-top-opacity")).toBe("0.5");
    expect(target.values.get("--sidebar-scroll-bottom-opacity")).toBe("1");
  });
});
