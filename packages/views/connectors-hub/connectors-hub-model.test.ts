import { describe, expect, test } from "bun:test";
import type { CaptainCard, Connector, ExecutionTarget } from "@ton618/core";
import {
  connectorRowMeta,
  connectorRuntimeLabel,
  connectorStatusSummary,
  hubConnectors,
  isManagedConnectorAgent,
  matchesConnectorFilter,
  matchesConnectorQuery,
  resolveBoundAgent,
  unboundConnectorAgents,
  type ConnectorWithAgentMeta,
} from "./connectors-hub-model";

const AT = "2026-12-28T10:00:00Z";

function makeAgent(over: Omit<Partial<CaptainCard>, "captainKind"> & { captainKind?: string }): CaptainCard {
  return {
    id: "ag-1",
    workspaceId: "ws-1",
    targetId: "tgt-mac",
    targetName: "Mac Studio",
    cwd: "/tmp",
    title: "Feishu Support",
    harness: "claude-code",
    modelKey: "claude-sonnet-5-6",
    routeId: "official",
    effort: "high",
    status: "idle",
    isCaptain: true,
    captainKind: "connector",
    runOn: "cloud",
    createdAt: AT,
    updatedAt: AT,
    lastActivityAt: AT,
    crewCount: 0,
    openCrewCount: 0,
    needsYou: false,
    ...over,
  } as CaptainCard;
}

function makeConnector(over: Partial<ConnectorWithAgentMeta>): ConnectorWithAgentMeta {
  return {
    id: "conn-1",
    kind: "lark",
    scope: "bot",
    name: "Support Bot",
    botId: "ag-1",
    enabled: true,
    status: "running",
    firstMessageAt: AT,
    lark: {
      appId: "cli_abc123",
      domain: "feishu",
      botName: "Support Bot",
    },
    createdAt: AT,
    updatedAt: AT,
    ...over,
  };
}

describe("connectors-hub-model (TON-606)", () => {
  test("hubConnectors excludes workstream-scoped workspace Lark bots", () => {
    const regular = makeConnector({ id: "c1", scope: "bot" });
    const wsBot = makeConnector({ id: "c2", scope: "workstreams", botId: "" });
    expect(hubConnectors([regular, wsBot]).map((c) => c.id)).toEqual(["c1"]);
  });

  test("resolves bound managed agent across live agents and connector summary metadata", () => {
    const cloudAgent = makeAgent({ id: "ag-cloud", title: "Cloud Desk", runOn: "cloud", targetId: "" });
    const deviceTarget = {
      id: "tgt-mac",
      name: "Mac Studio",
      kind: "local",
      nodeId: "n1",
      status: "online",
      harnesses: [],
      createdAt: AT,
      updatedAt: AT,
    } as unknown as ExecutionTarget;

    const cCloud = makeConnector({ botId: "ag-cloud", conversationCount: 4 });
    const resolvedCloud = resolveBoundAgent(
      cCloud,
      new Map([[cloudAgent.id, cloudAgent]]),
      new Map([[deviceTarget.id, deviceTarget]]),
    );
    expect(resolvedCloud?.title).toBe("Cloud Desk");
    expect(connectorRuntimeLabel(resolvedCloud)).toBe("Cloud");
    expect(connectorRowMeta(cCloud, resolvedCloud, "Sonnet 5.6")).toBe(
      "Cloud Desk · Sonnet 5.6 · 4 chats · Members",
    );

    // Fallback when agent isn't in local cache yet (uses TON-605 connector metadata)
    const cMeta = makeConnector({
      botId: "ag-device",
      agentTitle: "Local Ops",
      agentRunOn: "target",
      agentTargetName: "Mac Studio",
      agentModelKey: "gpt-5",
    });
    const resolvedMeta = resolveBoundAgent(cMeta, new Map(), new Map([[deviceTarget.id, deviceTarget]]));
    expect(resolvedMeta?.title).toBe("Local Ops");
    expect(connectorRuntimeLabel(resolvedMeta)).toBe("Mac Studio");
  });

  test("identifies unbound managed connector agents without leaking regular captains", () => {
    const bound = makeAgent({ id: "ag-1", captainKind: "connector" });
    const free = makeAgent({ id: "ag-2", title: "Backup Agent", captainKind: "connector" });
    const regular = makeAgent({ id: "cap-1", title: "Sidebar Captain", captainKind: "" });
    const conn = makeConnector({ botId: "ag-1" });

    expect(isManagedConnectorAgent(bound)).toBe(true);
    expect(isManagedConnectorAgent(regular)).toBe(false);
    expect(unboundConnectorAgents([bound, free, regular], [conn]).map((a) => a.id)).toEqual(["ag-2"]);
  });

  test("filters by status and searches across bot name, agent name, runtime, and App ID", () => {
    const active = makeConnector({ enabled: true, status: "running", firstMessageAt: AT });
    const paused = makeConnector({ id: "c2", enabled: false, status: "disabled" });
    const agent = resolveBoundAgent(active, new Map([["ag-1", makeAgent({})]]), new Map());

    expect(connectorStatusSummary(active).label).toBe("Connected");
    expect(connectorStatusSummary(paused).label).toBe("Paused");
    expect(matchesConnectorFilter(active, "Connected")).toBe(true);
    expect(matchesConnectorFilter(paused, "Connected")).toBe(false);
    expect(matchesConnectorFilter(paused, "Paused")).toBe(true);

    expect(matchesConnectorQuery(active, agent, "support bot")).toBe(true);
    expect(matchesConnectorQuery(active, agent, "cli_abc123")).toBe(true);
    expect(matchesConnectorQuery(active, agent, "cloud")).toBe(true);
    expect(matchesConnectorQuery(active, agent, "missing")).toBe(false);
  });
});
