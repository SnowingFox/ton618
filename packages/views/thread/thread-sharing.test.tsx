import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter } from "react-router-dom";
import {
  CoreProvider,
  queryKeys,
  useCore,
  workspaceKeys,
  type AuthMe,
  type PlatformAdapter,
  type Thread,
  type WorkspaceMember,
} from "@ton618/core";
import { DropdownMenu, TooltipProvider } from "@ton618/ui";
import { WebNavigationProvider } from "../navigation/web";
import { ReadOnlyComposer } from "./read-only-composer";
import { ThreadOverflowMenuItems, ThreadTopBarActions } from "./thread-actions-menu";
import { ThreadReadOnlyContext } from "./thread-read-only";
import { ThreadSharePanel } from "./thread-share-popover";
import { SetupEnvironmentLine } from "./setup-environment-block";

const STUB_PLATFORM: PlatformAdapter = {
  isDesktop: false,
  os: "web",
  apiBaseUrl: "http://127.0.0.1:8618",
  wsBaseUrl: "ws://127.0.0.1:8618",
  openExternal: () => undefined,
};

const WS = "ws-team";

const THREAD: Thread = {
  id: "th-1",
  workspaceId: WS,
  targetId: "local",
  cwd: "/repo",
  title: "Fix the login flow",
  harness: "claude-code",
  modelKey: "claude-sonnet-5-5",
  routeId: "default",
  effort: "high",
  status: "idle",
  createdByUserId: "u-ana",
  visibility: "workspace",
  editorUserIds: ["u-ben"],
  createdAt: "2026-12-14T08:00:00Z",
  updatedAt: "2026-12-14T08:00:00Z",
  lastActivityAt: "2026-12-14T08:00:00Z",
};

const MEMBERS: WorkspaceMember[] = [
  { userId: "u-ana", name: "Ana Ruiz", email: "ana@acme.dev", role: "member", joinedAt: "2026-12-01T00:00:00Z" },
  { userId: "u-ben", name: "Ben Ito", email: "ben@acme.dev", role: "member", joinedAt: "2026-12-01T00:00:00Z" },
  { userId: "u-cy", name: "Cy Park", email: "cy@acme.dev", role: "member", joinedAt: "2026-12-01T00:00:00Z" },
];

function me(userId: string, role: AuthMe["role"] = "member"): AuthMe {
  return { kind: "user", workspaceId: WS, activeWorkspaceId: WS, userId, role, signedIn: true };
}

function Seed({ entries }: { entries: Array<[readonly unknown[], unknown]> }): null {
  const { queryClient } = useCore();
  for (const [key, data] of entries) queryClient.setQueryData(key, data);
  return null;
}

function render(element: React.ReactElement, who: AuthMe | undefined): string {
  const entries: Array<[readonly unknown[], unknown]> = [[workspaceKeys.members(WS), MEMBERS]];
  if (who) entries.push([queryKeys.auth.me(), who]);
  return renderToStaticMarkup(
    <MemoryRouter>
      <WebNavigationProvider>
        <CoreProvider platform={STUB_PLATFORM} autoConnectWorkspaceEvents={false}>
          <TooltipProvider>
            <Seed entries={entries} />
            {element}
          </TooltipProvider>
        </CoreProvider>
      </WebNavigationProvider>
    </MemoryRouter>,
  );
}

const noop = () => undefined;
const topBar = (thread: Thread, shareOpen?: boolean) => (
  <ThreadTopBarActions
    thread={thread}
    usage={{ totalTokens: 0, totalCostUsd: 0, turnCount: 0, byModel: [] } as never}
    diffStats={{ fileCount: 0, additions: 0, deletions: 0 } as never}
    isStreaming={false}
    onRename={noop}
    onPinToggle={noop}
    onPromoteToCaptain={noop}
    onCompact={noop}
    onOpenChanges={noop}
    onArchiveToggle={noop}
    onDelete={noop}
    shareOpen={shareOpen}
  />
);

const overflowItems = (thread: Thread) => (
  <DropdownMenu>
    <ThreadOverflowMenuItems
      thread={thread}
      diffStats={{ fileCount: 0, additions: 0, deletions: 0 } as never}
      isStreaming={false}
      onRename={noop}
      onPinToggle={noop}
      onPromoteToCaptain={noop}
      onCompact={noop}
      onOpenChanges={noop}
      onArchiveToggle={noop}
      onDelete={noop}
      onCopyLink={noop}
      onCopyId={noop}
      onToggleUnread={noop}
      onOpenShare={noop}
      onOpenLarkDialog={noop}
      showWorkstreamLarkItem={false}
      boundLarkId=""
      boundLarkName=""
    />
  </DropdownMenu>
);

describe("ReadOnlyComposer (TON-116)", () => {
  test("one quiet line: View only + who to ask, no input or send", () => {
    const html = renderToStaticMarkup(<ReadOnlyComposer ownerName="Ana Ruiz" />);
    expect(html).toContain('data-slot="read-only-composer"');
    expect(html).toContain("View only");
    expect(html).toContain("Ask Ana Ruiz for edit access");
    expect(html).not.toContain("<textarea");
    expect(html).not.toContain("composer-send-button");
    expect(html).not.toContain("composer-stop-button");
    // No red, no blue: muted tones only.
    expect(html).not.toMatch(/text-(destructive|red|blue)/);
  });

  test("falls back to the owner role when the name is unknown", () => {
    expect(renderToStaticMarkup(<ReadOnlyComposer />)).toContain("Ask the thread&#x27;s owner for edit access");
    expect(renderToStaticMarkup(<ReadOnlyComposer isCaptain />)).toContain("Ask the captain&#x27;s owner for edit access");
  });

  test("keeps the composer's card surface and hairline (no layout jump)", () => {
    const html = renderToStaticMarkup(<ReadOnlyComposer />);
    expect(html).toContain("border-[0.5px] border-border-2");
    expect(html).toContain("rounded-[var(--radius-card)]");
  });
});

describe("Share control (TON-116, TON-318)", () => {
  test("Share is folded into the overflow (...) menu rather than a standalone header trigger", () => {
    for (const who of [me("u-ana"), me("u-cy"), undefined]) {
      const html = render(topBar(THREAD), who);
      expect(html).not.toContain('data-slot="thread-share-trigger"');
      expect(html).toContain('data-slot="thread-actions-trigger"');
    }

    const openHtml = render(topBar(THREAD, true), me("u-ana"));
    expect(openHtml).toContain('data-share-open="true"');
  });

  test("the overflow menu shows Share with a visibility hint for every viewer", () => {
    // Viewers (canEdit=false) see Share alongside Copy link while write actions stay hidden.
    const viewerHtml = render(overflowItems(THREAD), me("u-cy"));
    expect(viewerHtml).toContain('data-slot="thread-share-menu-item"');
    expect(viewerHtml).toContain(">Share<");
    expect(viewerHtml).toContain(">Workspace<");

    // Owners, editors, and local-mode callers (canEdit=true) also see Share
    // (side-thread fixture avoids Menu.Sub portal outside Positioner in SSR).
    const editableThread: Thread = { ...THREAD, parentThreadId: "th-parent" };
    for (const who of [me("u-ana"), me("u-ben"), undefined]) {
      const html = render(overflowItems(editableThread), who);
      expect(html).toContain('data-slot="thread-share-menu-item"');
      expect(html).toContain(">Share<");
      expect(html).toContain(">Workspace<");
    }

    const privateHtml = render(
      overflowItems({ ...editableThread, visibility: "private" }),
      me("u-ana"),
    );
    expect(privateHtml).toContain('data-slot="thread-share-menu-item"');
    expect(privateHtml).toContain(">Private<");
    expect(privateHtml).not.toContain(">Workspace<");
  });

  test("the open popover lists the owner and editors; the owner can add and remove", () => {
    const html = render(<ThreadSharePanel thread={THREAD} />, me("u-ana"));
    expect(html).toContain('data-slot="thread-share-panel"');
    expect(html).toContain("Workspace can view");
    expect(html).toContain("Ana Ruiz");
    expect(html).toContain("Ben Ito");
    expect(html).toContain('data-slot="thread-share-add"');
    expect(html).toContain('aria-label="Remove Ben Ito"');
    expect(html).toContain("Copy link");
  });

  test("a viewer sees who can edit but cannot change it", () => {
    const html = render(<ThreadSharePanel thread={THREAD} />, me("u-cy"));
    expect(html).toContain("Ben Ito");
    expect(html).not.toContain('data-slot="thread-share-add"');
    expect(html).not.toContain("Remove Ben Ito");
    expect(html).not.toContain('data-slot="thread-share-access"');
    expect(html).toContain("Only the owner can change who can edit.");
  });

  test("an editor cannot re-share", () => {
    const html = render(<ThreadSharePanel thread={THREAD} />, me("u-ben"));
    expect(html).not.toContain('data-slot="thread-share-add"');
    expect(html).toContain("you");
  });

  test("a private thread says so", () => {
    // A captain works with its owner's Git access, whoever messages it (TON-371).
    const captain = { ...THREAD, isCaptain: true };
    const line = "People who can message it can work in its project repository with";
    expect(render(<ThreadSharePanel thread={captain} />, me("u-ana"))).toContain(`${line} your access.`);
    expect(render(<ThreadSharePanel thread={captain} />, me("u-ben"))).toContain("Ana Ruiz&#x27;s access.");
    expect(render(<ThreadSharePanel thread={{ ...captain, captainKind: "workstream" }} />, me("u-ana"))).not.toContain(line);
    expect(render(<ThreadSharePanel thread={THREAD} />, me("u-ana"))).not.toContain(line);
    const html = render(<ThreadSharePanel thread={{ ...THREAD, visibility: "private" }} />, me("u-ana"));
    expect(html).toContain("Private");
    expect(html).toContain("Only people below can open it");
  });
});

describe("Read-only transcript controls (TON-116)", () => {
  test("a setup error keeps its message but hides the fix for viewers", () => {
    const view = {
      phase: "error",
      rawPhase: "error",
      repo: "acme/web",
      title: "Couldn't clone acme/web",
      error: "Couldn't clone acme/web: permission denied",
      errorReason: "permission denied",
      steps: [],
      fix: { kind: "retry", label: "Retry" },
    } as never;
    const thread = { id: "th-1", title: "x", targetId: "t1" };
    const editable = renderToStaticMarkup(
      <CoreProvider platform={STUB_PLATFORM} autoConnectWorkspaceEvents={false}>
        <SetupEnvironmentLine view={view} thread={thread} />
      </CoreProvider>,
    );
    const readOnly = renderToStaticMarkup(
      <CoreProvider platform={STUB_PLATFORM} autoConnectWorkspaceEvents={false}>
        <ThreadReadOnlyContext.Provider value>
          <SetupEnvironmentLine view={view} thread={thread} />
        </ThreadReadOnlyContext.Provider>
      </CoreProvider>,
    );
    expect(editable).toContain("Retry");
    expect(readOnly).toContain("Couldn&#x27;t clone acme/web");
    expect(readOnly).not.toContain(">Retry<");
  });
});
