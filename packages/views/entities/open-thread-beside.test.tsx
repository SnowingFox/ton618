import { afterEach, describe, expect, test } from "bun:test";
import * as React from "react";
import { useShellStore } from "@ton618/core";
import { mountHeadless, useHeadlessReactRoot } from "@ton618/ui/lib/headless-react-root";
import { NavigationProvider, type NavigationAdapter } from "../navigation";
import { ThreadPageScope, opensBeside, useOpenThread, type OpenThread } from "./open-thread-beside";

useHeadlessReactRoot();

// TON-219: one rule decides where a click on a thread goes. On a thread's page it opens beside the
// chat; everywhere else, on a phone, and inside the pane itself it opens the full page.

describe("opensBeside", () => {
  const page = { pageThreadId: "th-1", threadId: "th-2", isPhone: false };

  test("any other thread opens beside, on any thread page", () => {
    expect(opensBeside(page)).toBe(true);
    expect(opensBeside({ ...page, pageThreadId: "cap-1", threadId: "crew-of-someone-else" })).toBe(true);
  });

  test("the thread the page is already on does not", () => {
    expect(opensBeside({ ...page, threadId: "th-1" })).toBe(false);
  });

  test("a phone, and a place that is not a thread page, go to the full page", () => {
    expect(opensBeside({ ...page, isPhone: true })).toBe(false);
    expect(opensBeside({ ...page, pageThreadId: null })).toBe(false);
    expect(opensBeside({ ...page, threadId: "" })).toBe(false);
  });
});

describe("useOpenThread", () => {
  afterEach(() => useShellStore.getState().closeRightPanel());

  function mount(wrap: (probe: React.ReactNode) => React.ReactNode) {
    const pushed: string[] = [];
    const adapter: NavigationAdapter = {
      pathname: "/threads/th-1", searchParams: new URLSearchParams(), hash: "",
      push: (to) => void pushed.push(to), replace: () => undefined, back: () => undefined, forward: () => undefined,
    };
    let open: OpenThread | undefined;
    function Probe(): null {
      open = useOpenThread();
      return null;
    }
    const root = mountHeadless(<NavigationProvider adapter={adapter}>{wrap(<Probe />)}</NavigationProvider>);
    return { open: (...args: Parameters<OpenThread>) => open!(...args), pushed, root };
  }

  test("on a thread page it asks that page for a tab and stays there", () => {
    const { open, pushed, root } = mount((p) => <ThreadPageScope threadId="th-1">{p}</ThreadPageScope>);
    open({ id: "th-2" });
    expect(useShellStore.getState().rightPanel).toEqual({ kind: "thread", threadId: "th-1", openThreadId: "th-2" });
    expect(pushed).toEqual([]);
    root.unmount();
  });

  test("a link to the page's own thread stays a normal navigation", () => {
    const { open, pushed, root } = mount((p) => <ThreadPageScope threadId="th-1">{p}</ThreadPageScope>);
    open({ id: "th-1" });
    expect(useShellStore.getState().rightPanel).toBeNull();
    expect(pushed).toEqual(["/threads/th-1"]);
    root.unmount();
  });

  test("inside the pane it opens the full page, on the thread's own route", () => {
    const { open, pushed, root } = mount((p) => (
      <ThreadPageScope threadId="th-1">
        <ThreadPageScope threadId={null}>{p}</ThreadPageScope>
      </ThreadPageScope>
    ));
    open({ id: "th-2" });
    open({ id: "cap-1", isCaptain: true });
    open({ id: "ws-1", isCaptain: true, captainKind: "workstream" });
    expect(useShellStore.getState().rightPanel).toBeNull();
    expect(pushed).toEqual(["/threads/th-2", "/captains/cap-1", "/workstreams/ws-1"]);
    root.unmount();
  });

  test("outside a thread page (sidebar, search, Threads) it navigates", () => {
    const { open, pushed, root } = mount((p) => p);
    open({ id: "th-2" });
    expect(pushed).toEqual(["/threads/th-2"]);
    expect(useShellStore.getState().rightPanel).toBeNull();
    root.unmount();
  });
});
