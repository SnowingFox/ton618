import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter } from "react-router-dom";
import {
  CoreProvider,
  createDefaultQueryClient,
  groupMessageReactions,
  queryKeys,
  useCore,
  type AuthMe,
  type Connector,
  type ExecutionTarget,
  type PlatformAdapter,
  type Project,
  type Thread,
  type TurnReaction,
  type WorkstreamCard,
  type WorkstreamDetail,
} from "@ton618/core";
import { Dialog, TooltipProvider } from "@ton618/ui";
import { PersonAvatar } from "../automations/person-avatar";
import { AvatarEditor } from "../captains/avatar-editor";
import { captainAvatarRadius } from "../captains/captain-avatar";
import { WebNavigationProvider } from "../navigation/web";
import { ChatMessageActions } from "../thread/chat-message-actions";
import { ChatReactionChips } from "../thread/chat-reaction-chips";
import { CloudFooterSummary } from "../thread/cloud-footer";
import { TargetFooterPopover } from "../thread/target-footer-popover";
import { ChatRoomContext, type ChatRoom } from "./chat-presentation";
import { NewWorkstreamForm } from "./new-workstream-dialog";
import { WorkstreamPreviewCanvas } from "./workstream-preview-canvas";
import { WorkstreamHeaderPeople } from "./workstream-header-people";
import { WorkstreamTitleLarkMark } from "./workstream-lark-dialog";
import { WorkstreamsLarkBlock } from "./workstreams-lark-block";

const STUB_PLATFORM: PlatformAdapter = {
  isDesktop: false,
  os: "web",
  apiBaseUrl: "http://127.0.0.1:18618",
  wsBaseUrl: "ws://127.0.0.1:18618",
  openExternal: () => undefined,
};

const WS_ID = "ws-v4";
const VIEWER: AuthMe = {
  kind: "user",
  workspaceId: WS_ID,
  activeWorkspaceId: WS_ID,
  userId: "u-ana",
  name: "Ana Ruiz",
  role: "owner",
  signedIn: true,
};

const PROJECTS: Project[] = [
  {
    id: "proj-1",
    workspaceId: WS_ID,
    name: "ton618",
    targetId: "tgt-local",
    cwd: "/repo/ton618",
    createdAt: "2026-12-01T00:00:00Z",
    updatedAt: "2026-12-01T00:00:00Z",
  },
];

const LOCAL_TARGET: ExecutionTarget = {
  id: "tgt-local",
  workspaceId: WS_ID,
  nodeId: "node-local",
  name: "MacBook Pro",
  kind: "local",
  status: "online",
  defaultCwd: "/repo/ton618",
  harnesses: [],
  isDefault: true,
  createdAt: "2026-12-01T00:00:00Z",
  updatedAt: "2026-12-01T00:00:00Z",
};

const WORKSPACE_LARK_BOT: Connector = {
  id: "conn-ws-lark",
  workspaceId: WS_ID,
  kind: "lark",
  scope: "workstreams",
  name: "Workstreams Bot",
  botId: "",
  enabled: true,
  status: "running",
  firstMessageAt: "2026-12-20T09:00:00Z",
  canManage: true,
  lark: { appId: "cli_ws_bot", domain: "feishu", botName: "Ton618 Workstreams", allowedUsers: [] },
  createdAt: "2026-12-20T08:00:00Z",
  updatedAt: "2026-12-20T09:00:00Z",
};

const BOUND_WS_CARD: WorkstreamCard = {
  id: "bot-ws-1",
  workspaceId: WS_ID,
  targetId: "cloud",
  cwd: "/workspace",
  title: "Billing v2",
  status: "idle",
  harness: "claude-code",
  modelKey: "claude-opus-5-5",
  routeId: "default",
  effort: "xhigh",
  createdByUserId: "u-ana",
  createdAt: "2026-12-20T09:00:00Z",
  updatedAt: "2026-12-20T10:00:00Z",
  lastActivityAt: "2026-12-20T10:00:00Z",
  crewCount: 0,
  openCrewCount: 0,
  needsYou: false,
  members: [{ userId: "u-ana", name: "Ana Ruiz", owner: true }],
  chat: {
    available: true,
    provider: "lark",
    connectorId: WORKSPACE_LARK_BOT.id,
    externalChatId: "oc_billing",
    name: "Billing Team",
    botName: "Ton618 Workstreams",
    status: "running",
  },
};

const BOUND_WS_CARD_2: WorkstreamCard = {
  ...BOUND_WS_CARD,
  id: "bot-ws-2",
  title: "Infra Alerts",
  chat: {
    available: true,
    provider: "lark",
    connectorId: WORKSPACE_LARK_BOT.id,
    externalChatId: "oc_infra",
    name: "Infra On-Call",
    botName: "Ton618 Workstreams",
    status: "running",
  },
};

function Seed({ entries }: { entries: Array<[readonly unknown[], unknown]> }): null {
  const { queryClient } = useCore();
  for (const [key, data] of entries) queryClient.setQueryData(key, data);
  return null;
}

function renderWithProviders(
  element: React.ReactElement,
  entries: Array<[readonly unknown[], unknown]> = [],
  queryClient?: ReturnType<typeof createDefaultQueryClient>,
): string {
  const seeded: Array<[readonly unknown[], unknown]> = [
    [queryKeys.auth.me(), VIEWER],
    [queryKeys.projects.all, PROJECTS],
    [queryKeys.targets.all, [LOCAL_TARGET]],
    ...entries,
  ];
  return renderToStaticMarkup(
    <MemoryRouter>
      <WebNavigationProvider>
        <CoreProvider platform={STUB_PLATFORM} queryClient={queryClient} autoConnectWorkspaceEvents={false}>
          <TooltipProvider>
            <Seed entries={seeded} />
            {element}
          </TooltipProvider>
        </CoreProvider>
      </WebNavigationProvider>
    </MemoryRouter>,
  );
}

describe("Workstreams v4 (TON-242)", () => {
  test("Capy-style New Workstream dialog keeps the v4 form beside the live preview canvas", () => {
    const html = renderWithProviders(
      <Dialog open>
        <NewWorkstreamForm />
      </Dialog>,
    );
    expect(html).toContain("New Workstream");
    expect(html).toContain('placeholder="Name this workstream"');
    expect(html).toContain("Project");
    expect(html).toContain("Machine");
    expect(html).toContain("Model");
    expect(html).toContain("People");
    expect(html).toContain("Owner");
    expect(html).toContain("Create workstream");
    expect(html).toContain('data-slot="workstream-preview"');
    expect(html).toContain("Untitled workstream");
    expect(html).toContain("1 editor");
    expect(html).toContain("Visibility unconfirmed");
    expect(html).not.toContain("lucide-lock");
    expect(html).not.toContain("Only you");
    expect(html).not.toContain("Custom · set it up from scratch");
    expect(html).not.toContain("Where it runs");
    expect(html).not.toContain("Start workstream");
    // Avatar trigger matches 80x80 size and exact radius
    expect(html).toContain('data-slot="avatar-editor-trigger"');
    expect(html).toContain(`width:80px;height:80px;border-radius:${captainAvatarRadius(80)}px`);
  });

  test("workstream visibility follows changing workspace policy even with a single editor", () => {
    const client = createDefaultQueryClient();
    client.setQueryDefaults(queryKeys.bootstrap(), { enabled: false });
    const render = (allowPrivateThreads: boolean | undefined, id = WS_ID) => {
      client.setQueryData(queryKeys.bootstrap(), {
        workspace: { id, allowPrivateThreads, defaultThreadVisibility: "workspace" },
      });
      return renderWithProviders(<Dialog open><NewWorkstreamForm /></Dialog>, [], client);
    };
    const restricted = render(true);
    expect(restricted).toContain("Private to editors");
    expect(restricted).toContain("lucide-lock");
    const visible = render(false);
    expect(visible).toContain("Workspace can view");
    expect(visible).toContain("1 editor");
    expect(visible).not.toContain("lucide-lock");
    expect(visible).not.toContain("Only you");
    for (const unknown of [render(undefined), render(true, "previous-workspace")]) {
      expect(unknown).toContain("Visibility unconfirmed");
      expect(unknown).not.toContain("lucide-lock");
    }
    client.clear();
  });

  test.each([
    ["private", "Private to editors"],
    ["workspace", "Workspace can view"],
    ["unknown", "Visibility unconfirmed"],
  ] as const)("inviting collaborators keeps %s visibility separate from the editor count", (visibility, label) => {
    const html = renderToStaticMarkup(
      <WorkstreamPreviewCanvas
        name="Release Ops"
        avatar={{ kind: "pixel", value: "cat", background: "oklch(30% 0.004 286)" }}
        seed="release-ops"
        runtimeLabel="Build laptop"
        runtimeKind="device"
        projectName="Launch plan"
        visibility={visibility}
        people={[
          { id: "u-ana", name: "Ana Ruiz" },
          { id: "u-ben", name: "Ben Okafor" },
          { id: "u-cora", name: "Cora Singh" },
        ]}
      />,
    );
    expect(html).toContain("Release Ops");
    expect(html).toContain("Launch plan");
    expect(html).toContain("Build laptop");
    expect(html).toContain(label);
    expect(html.includes("lucide-lock")).toBe(visibility === "private");
    expect(html).not.toContain("Shared · 3 people");
    expect(html.match(/class="ws-gather"/g)).toHaveLength(3);
    expect(html.match(/data-slot="workstream-preview-person"/g)).toHaveLength(3);
    expect(html.match(/class="ws-distribute"/g)).toHaveLength(3);
    expect(html.match(/class="ws-task"/g)).toHaveLength(3);
    expect(html).toContain("prefers-reduced-motion: no-preference");
    expect(html).toContain('data-slot="workstream-preview"');
  });

  test("Avatar centering: PersonAvatar SVG has size-full, single-member header trigger is circular, AvatarEditor matches CaptainAvatar radius", () => {
    const personHtml = renderToStaticMarkup(<PersonAvatar seed="u-ana" size={24} />);
    expect(personHtml).toContain('class="size-full"');

    const singleWs: WorkstreamDetail = {
      ...BOUND_WS_CARD,
      cloudAvailable: true,
      canManageMembers: true,
    };
    const headerHtml = renderWithProviders(
      <WorkstreamHeaderPeople workstreamId={singleWs.id} />,
      [[queryKeys.workstreams.detail(singleWs.id), singleWs]],
    );
    expect(headerHtml).toContain("rounded-full");
    expect(headerHtml).toContain("size-7");

    const editorHtml = renderWithProviders(
      <AvatarEditor avatar={{ kind: "pixel", value: "cat", background: "oklch(30% 0.004 286)" }} name="WS" onChange={() => {}} size={72} />,
    );
    expect(editorHtml).toContain(`width:72px;height:72px;border-radius:${captainAvatarRadius(72)}px`);
  });

  test("WorkstreamsLarkBlock renders not-set-up, connected-empty, and connected-with-2-bound-workstreams states", () => {
    const notSetUpHtml = renderWithProviders(
      <WorkstreamsLarkBlock workstreams={[]} />,
      [[queryKeys.connectors.all, []]],
    );
    expect(notSetUpHtml).toContain('data-state="unconfigured"');
    expect(notSetUpHtml).toContain("Lark for Workstreams");
    expect(notSetUpHtml).toContain("Connect Lark bot");
    expect(notSetUpHtml).toContain("Use existing app");

    const connectedEmptyHtml = renderWithProviders(
      <WorkstreamsLarkBlock workstreams={[]} />,
      [[queryKeys.connectors.all, [WORKSPACE_LARK_BOT]]],
    );
    expect(connectedEmptyHtml).toContain('data-state="connected"');
    expect(connectedEmptyHtml).toContain("Ton618 Workstreams");
    expect(connectedEmptyHtml).toContain("Bind a Lark group…");

    const twoBoundHtml = renderWithProviders(
      <WorkstreamsLarkBlock workstreams={[BOUND_WS_CARD, BOUND_WS_CARD_2]} />,
      [[queryKeys.connectors.all, [WORKSPACE_LARK_BOT]]],
    );
    expect(twoBoundHtml).toContain("2 workstreams bound");
    expect(twoBoundHtml).toContain("Billing v2");
    expect(twoBoundHtml).toContain("Billing Team");
    expect(twoBoundHtml).toContain("Infra Alerts");
    expect(twoBoundHtml).toContain("Infra On-Call");
  });

  test("WorkstreamTitleLarkMark renders tiny Lark mark only when bound", () => {
    const wsThread: Thread = {
      id: BOUND_WS_CARD.id,
      workspaceId: WS_ID,
      targetId: "tgt-local",
      cwd: "/repo/ton618",
      title: "Billing v2",
      isCaptain: true,
      captainKind: "workstream",
      harness: "claude-code",
      modelKey: "claude-opus-5-5",
      routeId: "default",
      effort: "xhigh",
      status: "idle",
      createdAt: "2026-12-20T09:00:00Z",
      updatedAt: "2026-12-20T10:00:00Z",
      lastActivityAt: "2026-12-20T10:00:00Z",
    };

    const boundDetail: WorkstreamDetail = { ...BOUND_WS_CARD, cloudAvailable: true };
    const boundHtml = renderWithProviders(
      <WorkstreamTitleLarkMark thread={wsThread} />,
      [[queryKeys.workstreams.detail(wsThread.id), boundDetail]],
    );
    expect(boundHtml).toContain('data-slot="workstream-title-lark-mark"');
    expect(boundHtml).toContain("Bound to Lark group: Billing Team");

    const unboundDetail: WorkstreamDetail = {
      ...BOUND_WS_CARD,
      cloudAvailable: true,
      chat: { available: true },
    };
    const unboundHtml = renderWithProviders(
      <WorkstreamTitleLarkMark thread={wsThread} />,
      [[queryKeys.workstreams.detail(wsThread.id), unboundDetail]],
    );
    expect(unboundHtml).toBe("");
  });

  test("Device workstream renders DeviceTargetFooter (never forced to Cloud) and Cloud workstream allows switching to a device", () => {
    const deviceWsThread: Thread = {
      id: "bot-ws-dev",
      workspaceId: WS_ID,
      targetId: LOCAL_TARGET.id,
      cwd: "/repo/ton618",
      title: "Local WS",
      isCaptain: true,
      captainKind: "workstream",
      harness: "claude-code",
      modelKey: "claude-opus-5-5",
      routeId: "default",
      effort: "high",
      status: "idle",
      createdAt: "2026-12-20T09:00:00Z",
      updatedAt: "2026-12-20T10:00:00Z",
      lastActivityAt: "2026-12-20T10:00:00Z",
    };
    const footerHtml = renderWithProviders(
      <TargetFooterPopover thread={deviceWsThread} target={LOCAL_TARGET} branch="main" />,
      [[queryKeys.targets.git(LOCAL_TARGET.id, "/repo/ton618"), { isRepo: true, branch: "main", dirty: false }]],
    );
    expect(footerHtml).toContain("MacBook Pro");
    expect(footerHtml).not.toContain('data-slot="composer-cloud-footer"');

    const cloudWsThread: Thread = { ...deviceWsThread, targetId: "tgt-cloud-ws", runOn: "cloud" };
    const summaryHtml = renderWithProviders(
      <CloudFooterSummary
        thread={cloudWsThread}
        sandbox={null}
        state={{ label: "Sleeping", tone: "sleeping" }}
        config={undefined}
        onSwitch={() => {}}
        onClose={() => {}}
      />,
    );
    expect(summaryHtml).toContain('data-slot="footer-switch-runtime"');
    expect(summaryHtml).toContain("Continue on a device…");
  });

  test("Per-message reactions tuck crisply against bubble bottom edge without user/assistant collision, and hover actions use borderless side-mounted sticky rails (TON-315)", () => {
    const reactions: TurnReaction[] = [
      { turnId: "t-1", threadId: "bot-ws-1", messageKey: "user", userId: "u-ana", userName: "Ana Ruiz", emoji: "👍", createdAt: "", updatedAt: "" },
      { turnId: "t-1", threadId: "bot-ws-1", messageKey: "user", userId: "u-ben", userName: "Ben Okafor", emoji: "👍", createdAt: "", updatedAt: "" },
      { turnId: "t-1", threadId: "bot-ws-1", messageKey: "assistant", userId: "u-ben", userName: "Ben Okafor", emoji: "🎉", createdAt: "", updatedAt: "" },
    ];

    expect(groupMessageReactions(reactions, "user", "u-ana")).toEqual([
      { emoji: "👍", count: 2, mine: true, names: ["You", "Ben Okafor"] },
    ]);
    expect(groupMessageReactions(reactions, "assistant", "u-ana")).toEqual([
      { emoji: "🎉", count: 1, mine: false, names: ["Ben Okafor"] },
    ]);

    const room: ChatRoom = {
      members: [
        { userId: "u-ana", name: "Ana Ruiz", owner: true },
        { userId: "u-ben", name: "Ben Okafor" },
      ],
      viewerId: "u-ana",
      captain: { id: "bot-ws-1", name: "Billing v2" },
    };

    const userChipsHtml = renderWithProviders(
      <ChatRoomContext.Provider value={room}>
        <ChatReactionChips threadId="bot-ws-1" turnId="t-1" messageKey="user" isMine />
      </ChatRoomContext.Provider>,
      [[queryKeys.reactions.turn("bot-ws-1", "t-1"), { reactions }]],
    );
    expect(userChipsHtml).toContain('data-slot="chat-reaction-chips"');
    expect(userChipsHtml).toContain("-mt-1.5");
    expect(userChipsHtml).toContain("mr-1.5");
    expect(userChipsHtml).toContain("bg-card");
    expect(userChipsHtml).toContain('data-mine="true"');
    expect(userChipsHtml).toContain("👍");
    expect(userChipsHtml).toContain(">2<");
    expect(userChipsHtml).toContain("You, Ben Okafor");
    expect(userChipsHtml).not.toContain("🎉");

    const assistantChipsHtml = renderWithProviders(
      <ChatRoomContext.Provider value={room}>
        <ChatReactionChips threadId="bot-ws-1" turnId="t-1" messageKey="assistant" />
      </ChatRoomContext.Provider>,
      [[queryKeys.reactions.turn("bot-ws-1", "t-1"), { reactions }]],
    );
    expect(assistantChipsHtml).toContain("-mt-1.5");
    expect(assistantChipsHtml).toContain("ml-1.5");
    expect(assistantChipsHtml).toContain("🎉");
    expect(assistantChipsHtml).toContain(">1<");
    expect(assistantChipsHtml).toContain("Ben Okafor");
    expect(assistantChipsHtml).not.toContain('data-mine="true"');
    expect(assistantChipsHtml).not.toContain("👍");

    // Left-aligned captain/teammate rail: right side of bubble, sticky, borderless (no bg-popover pill)
    const leftActionsHtml = renderWithProviders(
      <ChatMessageActions threadId="bot-ws-1" turnId="t-1" messageKey="assistant" text="hi" />,
    );
    expect(leftActionsHtml).toContain('data-bubble-actions="true"');
    expect(leftActionsHtml).toContain("sm:pointer-events-none sm:absolute sm:inset-y-0");
    expect(leftActionsHtml).toContain("sm:left-full sm:pl-1");
    expect(leftActionsHtml).toContain(
      "sm:*:pointer-events-auto sm:*:sticky sm:*:top-0 md:*:top-(--scroll-fade-ramp,32px)",
    );
    expect(leftActionsHtml).toContain("max-sm:hidden");
    expect(leftActionsHtml).toContain('aria-label="React to message"');
    expect(leftActionsHtml).toContain('aria-label="Reply to message"');
    expect(leftActionsHtml).toContain('aria-label="Copy message"');
    expect(leftActionsHtml).toContain('aria-label="More message actions"');
    expect(leftActionsHtml).not.toContain("bg-popover");
    expect(leftActionsHtml).not.toContain("shadow-plate");
    expect(leftActionsHtml).not.toContain("sm:bottom-full");

    // Right-aligned own rail: mirrored on left side with Reply, Copy, Edit, More + inline <time>
    const ownActionsHtml = renderWithProviders(
      <ChatMessageActions
        threadId="bot-ws-1"
        turnId="t-1"
        messageKey="user"
        text="cool"
        isMine
        onEdit={() => {}}
        timestamp="1:07 PM"
        timestampIso="2026-12-21T13:07:00Z"
        showTimestamp
      />,
    );
    expect(ownActionsHtml).toContain('data-bubble-actions="true"');
    expect(ownActionsHtml).toContain("sm:right-full sm:justify-end sm:pr-1");
    expect(ownActionsHtml).toContain('aria-label="Reply to message"');
    expect(ownActionsHtml).toContain('aria-label="Copy message"');
    expect(ownActionsHtml).toContain('aria-label="Edit message"');
    expect(ownActionsHtml).toContain('aria-label="More message actions"');
    expect(ownActionsHtml).not.toContain('aria-label="React to message"');
    expect(ownActionsHtml).toContain('<time data-slot="chat-action-timestamp"');
    expect(ownActionsHtml).toContain("1:07 PM");
    expect(ownActionsHtml).not.toContain("bg-popover");
    // <time> sits beside the bubble after the action icons (matching image-6.png)
    expect(ownActionsHtml.indexOf('aria-label="More message actions"')).toBeLessThan(
      ownActionsHtml.indexOf('data-slot="chat-action-timestamp"'),
    );
  });
});
