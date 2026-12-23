import { describe, expect, test } from "bun:test";
import type * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter } from "react-router-dom";
import {
  CoreProvider, createDefaultQueryClient, queryKeys,
  type Issue, type PlatformAdapter, type QuestionBlock, type Thread,
} from "@ton618/core";
import { TooltipProvider } from "@ton618/ui";
import { WebNavigationProvider } from "../navigation/web";
import { summarizeActivity } from "./activity-tray";
import { captainRequests } from "./captain-requests-model";
import { ThreadBottomDock, type ThreadBottomDockProps } from "./thread-bottom-dock";
import type { RequestTraysState } from "./use-request-trays";

const platform: PlatformAdapter = {
  isDesktop: false, os: "web", apiBaseUrl: "http://127.0.0.1:1", wsBaseUrl: "ws://127.0.0.1:1",
  openExternal: () => undefined,
};
const at = "2026-12-22T10:00:00Z";
const captain: Thread = {
  id: "cap", workspaceId: "ws", targetId: "local", cwd: "/tmp", title: "Atlas", harness: "claude-code",
  modelKey: "claude-opus-5-6", routeId: "default", effort: "high", status: "idle", isCaptain: true,
  createdAt: at, updatedAt: at, lastActivityAt: at,
};
const statusOnly: Issue = {
  id: "i1", code: "TON-1", number: 1, title: "Create the GitHub App", status: "needs_you", priority: "high",
  captainId: "cap", needsYou: true, createdAt: at, updatedAt: at,
};
const asked: Issue = {
  ...statusOnly, id: "i2", code: "TON-2", number: 2, title: "Storage",
  activeAsk: {
    id: "ask", issueId: "i2", question: "Which bucket should staging use?", status: "pending",
    allowOther: true, options: [{ label: "R2" }, { label: "Local" }], createdAt: at,
  },
};
const question: QuestionBlock = {
  id: "q", turnId: "turn", seq: 1, kind: "question", questionId: "q1", status: "pending",
  questions: [{ id: "a", header: "Region", prompt: "Which region?", options: [{ label: "EU" }], allowOther: false }],
};
const noop = () => undefined;
const usage = {
  totalTokens: 0, inputTokens: 0, outputTokens: 0, cacheReadTokens: 0, cacheWriteTokens: 0,
  reasoningTokens: 0, totalCostUsd: 0, turnCount: 0, byModel: [],
};

const trays = {
  pendingApprovals: [], activeApproval: null, approvalMinimized: false, setMinimizedApprovalId: noop,
  activeQuestion: null, questionMinimized: false, setMinimizedQuestionId: noop,
  activePlan: null, planDock: "hidden", setMinimizedPlanId: noop, setDismissedPlanId: noop,
  activeTrayKind: null, hasPill: false,
} as unknown as RequestTraysState;

function dock(patch: Partial<ThreadBottomDockProps> = {}): React.JSX.Element {
  return (
    <ThreadBottomDock
      threadId="cap" thread={captain} target={undefined} project={undefined} isBot isPhone={false}
      isLoading={false} targetsLoading={false} readOnly={false} ownerName={undefined} effectiveCwd="/tmp"
      composerCwd="/tmp" folder={{ cwd: "/tmp", byServer: false, isLoading: false, error: null, retry: noop }}
      onCloud={false} isStreaming={false} isSubmitting={false} reconnecting={false} branch={undefined}
      branchPr={undefined} sandboxStatus={undefined} rateLimitMessage={undefined}
      diffStats={{ additions: 0, deletions: 0, modified: 0, fileCount: 0, hasChanges: false }}
      showingChangesTab={false} onToggleDiff={noop} showPillStrip={false} showOtherPills={false}
      activitySummary={summarizeActivity([])} activityTab={null} activityVisible={false} onActivityTabChange={noop}
      crewPillValue={null} crewPillLeaving={false} onOpenCrewOverview={noop} integrationNotice={null}
      onOpenIntegrationNotice={noop} captainRequests={[]} requestsOpen={false} onOpenCaptainRequests={noop} onCloseCaptainRequests={noop} onOpenIssue={noop} trays={trays}
      onPlanApproved={noop} jumpVisible={false} jumpLeaving={false} onJumpToLatest={noop} chatRoom={null}
      queuedMessages={undefined} steerQueue={[]} onEditQueued={noop} onSendNowQueued={noop} onRemoveQueued={noop}
      answerAd={null} composerPlaceholder="Reply to Atlas" harness="claude-code" onHarnessChange={noop} modelKey="claude-opus-5-6"
      routeId="default" onSelectModel={noop} effort="high" onEffortChange={noop} fastMode={false} onFastModeChange={noop}
      planMode={false} onPlanModeChange={noop} permissionMode="bypassPermissions" onPermissionModeChange={noop}
      attachments={[]} onAddAttachment={noop} onRemoveAttachment={noop} onSubmit={noop} onSteer={noop} onSide={noop}
      onOpenOutcomes={noop} onCancel={noop} onCompact={noop} onClearComposer={noop} displayUsageTotals={usage}
      ownUsageTotals={usage} usageLoading={false} subagentUsage={[]}
      {...patch}
    />
  );
}

function render(element: React.ReactNode): string {
  const client = createDefaultQueryClient();
  client.setQueryData(queryKeys.issues.list({ captainId: "cap", status: "needs_you", limit: 250 }), [statusOnly, asked]);
  client.setQueryData(queryKeys.captains.crew("cap"), [{ ...captain, id: "crew", isCaptain: false, captainId: "cap", status: "awaiting_approval" }]);
  return renderToStaticMarkup(
    <MemoryRouter>
      <WebNavigationProvider>
        <CoreProvider platform={platform} queryClient={client} autoConnectWorkspaceEvents={false}>
          <TooltipProvider>{element}</TooltipProvider>
        </CoreProvider>
      </WebNavigationProvider>
    </MemoryRouter>,
  );
}

describe("Answer ads above the composer", () => {
  const thread = { ...captain, id: "private", isCaptain: false };
  const ordinary = { thread, threadId: thread.id, isBot: false };
  const ad = { brand: "Brand", title: "Title", text: "Text", cta: "Go", href: "https://example.test/", view: "token" };

  for (const [label, answerAd] of [["Sample ad", "sample"], ["Ad", ad]] as const) {
    test(`${label} sits directly above the composer, with spacing supplied by the dock`, () => {
      const html = render(dock({ ...ordinary, answerAd, isPhone: answerAd === "sample" }));
      expect(html.match(/data-slot="answer-ad"/g)).toHaveLength(1);
      expect(html).toContain(`aria-label="${label}"`);
      expect(html).not.toMatch(/data-slot="answer-ad"[^>]*\bmb-3\b/);
      expect(html).toMatch(/<\/aside>(?:<\/div>)?<div data-slot="composer-card"/);
    });
  }

  test("no ad leaves no slot", () => {
    expect(render(dock(ordinary))).not.toContain('data-slot="answer-ad"');
  });
});

describe("ThreadBottomDock with requests waiting on the owner (TON-387)", () => {
  const requests = captainRequests([statusOnly, asked]);
  const waiting = { captainRequests: requests, showPillStrip: true, showOtherPills: true };

  test("one small button with the number, and none of the questions", () => {
    const html = render(dock(waiting));
    expect(html.match(/data-slot="captain-requests-pill"/g)).toHaveLength(1);
    expect(html).toContain('aria-label="Needs you, 2 open questions"');
    expect(html.match(/data-slot="composer-card"/g)).toHaveLength(1);
    for (const hidden of ["Which bucket", "Create the GitHub App", 'data-slot="question-tray"']) expect(html).not.toContain(hidden);
  });

  test("no button without requests, or while the questions are open", () => {
    for (const patch of [{ captainRequests: [] }, { captainRequests: undefined }, { requestsOpen: true, trays: { ...trays, activeTrayKind: "requests" as const } }]) {
      expect(render(dock({ ...waiting, ...patch }))).not.toContain("captain-requests-pill");
    }
  });

  test("the live turn's own question still docks above the composer", () => {
    const html = render(dock({ trays: { ...trays, activeQuestion: question, activeTrayKind: "question" } }));
    expect(html).toContain('data-slot="question-tray"');
    expect(html.indexOf("Which region?")).toBeLessThan(html.indexOf('data-slot="composer-card"'));
  });
});
