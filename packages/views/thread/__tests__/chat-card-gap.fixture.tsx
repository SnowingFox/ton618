/** Every card that outdents itself, in a captain chat and in a normal thread (TON-380). */
import * as React from "react";
import { createRoot } from "react-dom/client";
import { CoreProvider, createDefaultQueryClient, type PlanBlock } from "@ton618/core";
import { CollapsibleStep, ToolCallCard, TooltipProvider } from "@ton618/ui";
import { NavigationProvider } from "../../navigation";
import { ChatAnswerBubble, type ChatRoom } from "../../workstreams/chat-presentation";
import { WorkstreamCaptainFrame, type WorkstreamTurnMeta } from "../../workstreams/workstream-message-row";
import { BypassPermissionNotice } from "../bypass-permission-notice";
import { LlmErrorNotice } from "../llm-error-notice";
import { MachineFailureNotice } from "../machine-turn-status";
import { PlanCard } from "../plan-card";
import { RouteErrorNotice } from "../route-error-notice";

const noop = () => undefined;
const platform = { isDesktop: false, os: "macos" as const, apiBaseUrl: location.origin, wsBaseUrl: "wss://fixture.invalid", openExternal: noop };
const navigation = { pathname: "/captains/cap-1", searchParams: new URLSearchParams(), hash: "", push: noop, replace: noop, back: noop, forward: noop };
const room: ChatRoom = { viewerId: "u-me", members: [], captain: { id: "cap-1", name: "Atlas" } };
const meta: WorkstreamTurnMeta = { captainWorking: false, showThinkingLine: false, showInlineThinking: false };
const model = "claude-opus-5-6";
const plan: PlanBlock = {
  id: "p", turnId: "t", seq: 1, kind: "plan", planId: "p1", title: "Upgrade the payment SDK", status: "approved",
  markdown: "1. Bump the SDK\n2. Run the checkout tests", createdAt: "2026-12-22T10:00:00Z",
};

const CARDS: Record<string, React.ReactNode> = {
  route: <RouteErrorNotice code="magpie_unavailable" message="fetch failed" model={model} />,
  "managed-gateway": <LlmErrorNotice code="gateway_connection_error" message="connection reset" model={model} />,
  "user-gateway": <LlmErrorNotice code="user_gateway_error" message="502 Bad Gateway" model={model} />,
  bypass: <BypassPermissionNotice targetId="local" cwd="/tmp" />,
  machine: <MachineFailureNotice code="machine_unavailable" message="No machine answered" />,
  plan: <PlanCard threadId="cap-1" block={plan} />,
  tool: <ToolCallCard header="Bash">ok</ToolCallCard>,
  steps: <CollapsibleStep action="Ran 2 commands" defaultOpen><div data-slot="step-row">git status</div></CollapsibleStep>,
};

function Column({ name, chat }: { name: string; chat: ChatRoom | null }): React.JSX.Element {
  return (
    <section data-testid={name} data-slot="conversation-column" className="mx-auto flex w-full max-w-[740px] flex-col gap-4 px-4 py-4">
      {chat && <WorkstreamCaptainFrame room={chat} meta={meta}><ChatAnswerBubble>The build is green.</ChatAnswerBubble></WorkstreamCaptainFrame>}
      {Object.entries(CARDS).map(([card, element]) => (
        <div key={card} data-card={card}>
          <WorkstreamCaptainFrame room={chat} meta={meta}>{element}</WorkstreamCaptainFrame>
        </div>
      ))}
    </section>
  );
}

createRoot(document.getElementById("root")!).render(
  <CoreProvider platform={platform} queryClient={createDefaultQueryClient()} autoConnectWorkspaceEvents={false}>
    <NavigationProvider adapter={navigation}>
      <TooltipProvider>
        <Column name="chat" chat={room} />
        <Column name="thread" chat={null} />
      </TooltipProvider>
    </NavigationProvider>
  </CoreProvider>,
);
