import {
  isConnectorAgent,
  type CaptainAvatar,
  type CaptainCard,
  type Connector,
  type ExecutionTarget,
  type HarnessId,
} from "@ton618/core";
import {
  effectiveLarkAccess,
  larkAccessSummary,
  larkConnectionPhase,
  larkConnectionView,
  larkRegionLabel,
  type IntegrationTone,
  type LarkConnectionPhase,
} from "../settings/connectors/lark-integration-model";

export const CONNECTOR_FILTERS = ["All", "Connected", "Paused"] as const;
export type ConnectorListFilter = (typeof CONNECTOR_FILTERS)[number];

/** Connector with bound managed agent metadata (populated natively by TON-605). */
export type ConnectorWithAgentMeta = Connector;

export interface ResolvedConnectorAgent {
  id: string;
  title: string;
  avatar?: CaptainAvatar;
  runOn: "cloud" | "target";
  targetId?: string;
  targetName?: string;
  modelKey?: string;
  harness?: HarnessId;
  status?: string;
  card?: CaptainCard;
}

/** True when a thread/captain record is a managed connector agent (`captainKind === "connector"`). */
export function isManagedConnectorAgent(
  c: { isCaptain?: boolean; captainKind?: string; archived?: boolean } | undefined,
): boolean {
  if (!c || c.archived) return false;
  return isConnectorAgent(c) || c.captainKind === "connector";
}

/** Connectors managed on `/captains/connectors` (excludes the shared workspace Workstreams bot). */
export function hubConnectors(connectors: readonly Connector[]): Connector[] {
  return connectors
    .filter((c) => c.scope !== "workstreams")
    .sort((a, b) => Date.parse(b.updatedAt || b.createdAt || "0") - Date.parse(a.updatedAt || a.createdAt || "0"));
}

/** Resolve bound agent details from connector metadata + live managed agent list + targets. */
export function resolveBoundAgent(
  connector: Connector,
  agentsById: ReadonlyMap<string, CaptainCard>,
  targetsById: ReadonlyMap<string, ExecutionTarget>,
): ResolvedConnectorAgent | undefined {
  if (!connector.botId) return undefined;
  const card = agentsById.get(connector.botId);
  const rawRunOn = card?.runOn ?? connector.agentRunOn;
  const runOn: "cloud" | "target" = rawRunOn === "cloud" ? "cloud" : "target";
  const targetId = card?.targetId;
  const targetName =
    card?.targetName ??
    connector.agentTargetName ??
    (targetId ? targetsById.get(targetId)?.name : undefined);
  return {
    id: connector.botId,
    title: card?.title || connector.agentTitle || connector.botName || "Managed agent",
    avatar: card?.captainAvatar ?? connector.agentAvatar,
    runOn,
    targetId,
    targetName,
    modelKey: card?.modelKey ?? connector.agentModelKey,
    harness: card?.harness ?? connector.agentHarness,
    status: card?.status ?? connector.agentStatus,
    card,
  };
}

/** Managed connector agents that have no connector currently bound to them. */
export function unboundConnectorAgents(
  agents: readonly CaptainCard[],
  connectors: readonly Connector[],
): CaptainCard[] {
  const boundIds = new Set(connectors.filter((c) => c.scope !== "workstreams" && c.botId).map((c) => c.botId));
  return agents.filter((a) => isManagedConnectorAgent(a) && !boundIds.has(a.id));
}

export function connectorRuntimeLabel(agent: Pick<ResolvedConnectorAgent, "runOn" | "targetName"> | undefined): string {
  if (!agent) return "Unbound";
  if (agent.runOn === "cloud") return "Cloud";
  return agent.targetName?.trim() || "Device";
}

export function connectorStatusSummary(c: Connector): {
  phase: LarkConnectionPhase;
  tone: IntegrationTone;
  label: string;
  live: boolean;
} {
  const phase = larkConnectionPhase(c);
  const view = larkConnectionView(phase);
  const compactLabel =
    phase === "waiting" ? "Waiting" : phase === "disabled" ? "Paused" : view.label;
  return {
    phase,
    tone: view.tone,
    label: compactLabel,
    live: phase === "connected" || phase === "waiting",
  };
}

export function matchesConnectorFilter(c: Connector, filter: ConnectorListFilter): boolean {
  if (filter === "All") return true;
  if (filter === "Paused") return !c.enabled;
  return c.enabled;
}

export function matchesConnectorQuery(
  c: ConnectorWithAgentMeta,
  agent: ResolvedConnectorAgent | undefined,
  query: string,
): boolean {
  const q = query.trim().toLowerCase();
  if (!q) return true;
  return [
    c.name,
    c.lark?.botName,
    c.lark?.appId,
    c.kind === "lark" ? larkRegionLabel(c.lark?.domain) : c.kind,
    agent?.title,
    agent?.modelKey,
    agent?.runOn === "cloud" ? "cloud" : agent?.targetName,
  ]
    .filter(Boolean)
    .join("\n")
    .toLowerCase()
    .includes(q);
}

/** Concise middle metadata text for a connector row. */
export function connectorRowMeta(
  c: ConnectorWithAgentMeta,
  agent: ResolvedConnectorAgent | undefined,
  modelLabel?: string,
): string {
  const parts: string[] = [];
  if (agent?.title) parts.push(agent.title);
  if (modelLabel || agent?.modelKey) parts.push(modelLabel || agent?.modelKey || "");
  if (typeof c.conversationCount === "number" && c.conversationCount > 0) {
    parts.push(`${c.conversationCount} ${c.conversationCount === 1 ? "chat" : "chats"}`);
  }
  if (c.kind === "lark") {
    const access = effectiveLarkAccess(c);
    const shortAccess = access.mode === "members" ? (access.groupChats ? "Members" : "DMs only") : larkAccessSummary(access);
    parts.push(shortAccess);
  }
  return parts.filter(Boolean).join(" · ") || "No agent bound";
}
