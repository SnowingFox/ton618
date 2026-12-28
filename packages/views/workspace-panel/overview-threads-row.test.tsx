import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter } from "react-router-dom";
import {
  CoreProvider,
  createDefaultQueryClient,
  memoryQueryKeys,
  queryKeys,
  type PlatformAdapter,
  type Thread,
} from "@ton618/core";
import { TooltipProvider } from "@ton618/ui";
import { WebNavigationProvider } from "../navigation/web";
import { BotOverview } from "./bot-overview";

const PLATFORM: PlatformAdapter = {
  isDesktop: false,
  os: "web",
  apiBaseUrl: "http://127.0.0.1:1",
  wsBaseUrl: "ws://127.0.0.1:1",
  openExternal: () => undefined,
};

describe("Captain Overview > Threads row metadata (TON-594)", () => {
  test("omits · TH-xxxx thread code so the model name is not truncated", () => {
    const captain: Thread = {
      id: "cap-1",
      code: "TH-74",
      targetId: "local",
      cwd: "/repo",
      title: "ton618",
      harness: "claude-code",
      modelKey: "gemini-4-neon",
      routeId: "default",
      effort: "high",
      status: "idle",
      isCaptain: true,
      createdAt: "2026-12-20T00:00:00Z",
      updatedAt: "2026-12-28T00:00:00Z",
      lastActivityAt: "2026-12-28T00:00:00Z",
    };
    const crewMember: Thread = {
      id: "crew-1",
      code: "TH-2835",
      captainId: "cap-1",
      targetId: "local",
      cwd: "/repo",
      title: "The @ and / menus fit on the page",
      harness: "claude-code",
      modelKey: "gemini-4-neon",
      routeId: "default",
      effort: "high",
      status: "running",
      totalCostUsd: 154,
      createdAt: "2026-12-24T00:00:00Z",
      updatedAt: "2026-12-28T00:00:00Z",
      lastActivityAt: "2026-12-28T00:00:00Z",
    };

    const qc = createDefaultQueryClient();
    qc.setQueryData(queryKeys.issues.list({ captainId: "cap-1", limit: 250 }), []);
    qc.setQueryData(queryKeys.captains.crew("cap-1"), [crewMember]);
    qc.setQueryData(queryKeys.captains.crewUsage("cap-1"), [crewMember]);
    qc.setQueryData(queryKeys.automations.list({ captainId: "cap-1" }), []);
    qc.setQueryData(queryKeys.outcomes.list({ captainId: "cap-1", status: "active" }), []);
    qc.setQueryData(queryKeys.flows.list({ captainId: "cap-1", state: "active", limit: 60 }), []);
    qc.setQueryData(memoryQueryKeys.list("cap-1", { limit: 50 }), { entries: [], counts: { active: 0 } });
    qc.setQueryData(queryKeys.drive.summary("cap-1"), { fileCount: 0, folderCount: 0, recent: [] });
    qc.setQueryData(queryKeys.connectors.integrations("cap-1"), { providers: [] });
    qc.setQueryData(queryKeys.bots.prs("cap-1"), { pullRequests: [] });

    const html = renderToStaticMarkup(
      <MemoryRouter initialEntries={["/captains/cap-1"]}>
        <WebNavigationProvider>
          <CoreProvider platform={PLATFORM} queryClient={qc} autoConnectWorkspaceEvents={false}>
            <TooltipProvider>
              <BotOverview
                botId="cap-1"
                thread={captain}
                onOpenIssue={() => {}}
                onOpenSubagent={() => {}}
              />
            </TooltipProvider>
          </CoreProvider>
        </WebNavigationProvider>
      </MemoryRouter>,
    );

    expect(html).toContain("The @ and / menus fit on the page");
    expect(html).toContain("gemini-4-neon");
    expect(html).toContain("$154");
    expect(html).not.toContain("TH-2835");
  });
});
