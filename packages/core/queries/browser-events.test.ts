import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { QueryClient } from "@tanstack/react-query";
import type { BrowserHostStatus, BrowserTab } from "../protocol/browser";
import { applyWorkspaceEventToQueryClient, queryKeys } from "./keys";

const tab = (tabId: string, threadId?: string): BrowserTab => ({
  tabId,
  threadId,
  url: `https://${tabId}.test/`,
  title: tabId,
  loading: false,
  createdAt: "2026-12-10T00:00:00.000Z",
});

describe("browser.tabs workspace event", () => {
  it("mirrors the pushed tab list into the browser status query", () => {
    const qc = new QueryClient();
    qc.setQueryData<BrowserHostStatus>(queryKeys.browser.status(), {
      connected: true,
      host: { id: "h1", connectedAt: "2026-12-10T00:00:00.000Z" },
      tabs: [tab("a", "th")],
    });

    applyWorkspaceEventToQueryClient(qc, {
      type: "browser.tabs",
      status: "online",
      tabs: [tab("a", "th"), tab("b", "th")],
    });
    const online = qc.getQueryData<BrowserHostStatus>(queryKeys.browser.status());
    assert.equal(online?.connected, true);
    assert.equal(online?.host?.id, "h1");
    assert.deepEqual(online?.tabs.map((t) => t.tabId), ["a", "b"]);

    applyWorkspaceEventToQueryClient(qc, { type: "browser.tabs", status: "offline" });
    const offline = qc.getQueryData<BrowserHostStatus>(queryKeys.browser.status());
    assert.deepEqual(offline, { connected: false, host: undefined, tabs: [] });
  });
});
