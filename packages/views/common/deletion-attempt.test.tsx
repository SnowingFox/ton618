import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import * as React from "react";
import { flushSync } from "react-dom";
import { MemoryRouter } from "react-router-dom";
import { useWorkspaceStore } from "@ton618/core";
import { mountHeadless, useHeadlessReactRoot } from "@ton618/ui/lib/headless-react-root";
import { useNavigation, type NavigationAdapter } from "../navigation";
import { WebNavigationProvider } from "../navigation/web";
import { useStartDeletion, type DeletionAttempt } from "./deletion-attempt";

useHeadlessReactRoot();
const before = Object.getOwnPropertyDescriptor(globalThis, "history");
beforeAll(() => void Object.defineProperty(globalThis, "history", { value: { length: 1 }, configurable: true })); // the provider asks its length
afterAll(() => {
  if (before) Object.defineProperty(globalThis, "history", before);
  else Reflect.deleteProperty(globalThis, "history");
});

/** The sidebar on /threads/A. `drawn` is every page it has shown. */
function mount() {
  const drawn: string[] = [];
  let nav!: NavigationAdapter;
  let start!: () => DeletionAttempt;
  function Sidebar(): null {
    nav = useNavigation();
    start = useStartDeletion();
    if (drawn.at(-1) !== nav.pathname) drawn.push(nav.pathname);
    return null;
  }
  const app = (open: boolean) => <MemoryRouter initialEntries={["/threads/B", "/threads/A"]}><WebNavigationProvider>{open && <Sidebar />}</WebNavigationProvider></MemoryRouter>;
  const root = mountHeadless(app(true));
  const closeSidebar = () => flushSync(() => root.render(app(false)));
  const draws = async (path: string) => { while (drawn.at(-1) !== path) await new Promise((resolve) => setTimeout(resolve, 1)); };
  return { drawn, draws, closeSidebar, start: () => start(), push: (to: string) => nav.push(to), back: () => nav.back(), root };
}

// TON-538: the router draws a new page later than it changes the address, and an answer can come in between.
describe("a deletion that was started on A", () => {
  test("is not on its page for another person or workspace", () => {
    const app = mount();
    const attempt = app.start();
    useWorkspaceStore.setState((s) => ({ scopeRevision: s.scopeRevision + 1 }));
    expect(attempt.isOpen()).toBe(false);
    expect(attempt.isShown()).toBe(false);
    app.root.unmount();
  });

  test("is no longer on its page once the address is another one, before that page is drawn", async () => {
    for (const leave of ["push", "back"] as const) {
      const app = mount();
      const attempt = app.start();
      expect(attempt.isOpen()).toBe(true);
      if (leave === "push") app.push("/threads/B");
      else app.back();
      expect(app.drawn).toEqual(["/threads/A"]);
      expect(attempt.isOpen()).toBe(false);
      expect(attempt.isShown()).toBe(false);
      await app.draws("/threads/B");
      expect(attempt.isOpen()).toBe(false);
      app.root.unmount();
    }
  });

  test("is on its page again when the person comes back to A, and with another search or hash", async () => {
    const app = mount();
    const attempt = app.start();
    app.push("/threads/A?tab=files#end");
    expect(attempt.isOpen()).toBe(true);
    app.push("/threads/B");
    await app.draws("/threads/B");
    app.push("/threads/A");
    expect(app.drawn.at(-1)).toBe("/threads/B");
    expect(attempt.isOpen()).toBe(true); // the page may go on, but a question would close when A is drawn (TON-643)
    expect(attempt.isShown()).toBe(false);
    await app.draws("/threads/A");
    expect(attempt.isOpen()).toBe(true);
    expect(attempt.isShown()).toBe(true);
    app.closeSidebar();
    expect(attempt.isOpen()).toBe(true); // the page can go on without the place that asked
    expect(attempt.isShown()).toBe(false);
    app.root.unmount();
    expect(attempt.isOpen()).toBe(false); // the router is gone too: another tab of the desktop app is open
  });

  test("started while B is already in the address but A is still drawn, it moves nobody", async () => {
    const app = mount();
    app.push("/threads/B");
    const attempt = app.start();
    expect(app.drawn).toEqual(["/threads/A"]);
    expect(attempt.isOpen()).toBe(false);
    app.root.unmount();
  });
});
