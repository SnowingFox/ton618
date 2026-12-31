// A tab of the desktop app has no address bar. A late answer still has to know where the person is (TON-538).
import { expect, test } from "bun:test";
import { createElement } from "../packages/views/node_modules/react";
import { MemoryRouter } from "../packages/views/node_modules/react-router-dom";
import { mountHeadless, useHeadlessReactRoot } from "../packages/ui/lib/headless-react-root.ts";
import { DesktopNavigationProvider } from "../apps/desktop/src/renderer/src/platform/desktop-navigation.tsx";
import { useNavigation } from "../packages/views/navigation/index.tsx";

useHeadlessReactRoot();

test("a tab knows its address before the new page is drawn", () => {
  let nav;
  const Page = () => {
    nav = useNavigation();
    return null;
  };
  mountHeadless(createElement(MemoryRouter, { initialEntries: ["/threads/A"] }, createElement(DesktopNavigationProvider, { tabId: "tab" }, createElement(Page))));
  expect(nav.pathnameNow()).toBe("/threads/A");
  nav.push("/threads/B");
  expect(nav.pathname).toBe("/threads/A");
  expect(nav.pathnameNow()).toBe("/threads/B");
});
