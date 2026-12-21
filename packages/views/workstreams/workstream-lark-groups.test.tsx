import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter } from "react-router-dom";
import { CoreProvider, queryKeys, connectorIdentityKeys, useCore, type PlatformAdapter } from "@ton618/core";
import { TooltipProvider } from "@ton618/ui";
import { WebNavigationProvider } from "../navigation/web";
import { WorkstreamLarkGroupPicker } from "./workstream-lark-dialog";
import { WorkstreamsLarkBlock } from "./workstreams-lark-block";

const platform: PlatformAdapter = { isDesktop: false, os: "web", apiBaseUrl: "http://127.0.0.1:18618", wsBaseUrl: "ws://127.0.0.1:18618", openExternal: () => undefined };
const connector = { id: "conn-lark", workspaceId: "ws-1", kind: "lark", scope: "workstreams", name: "Workspace Lark", botId: "", enabled: true, status: "running", canManage: true, lark: { appId: "cli_test", domain: "feishu", botName: "Release Bot" } } as any;
const workstream = { id: "ws-1", workspaceId: "ws-1", title: "Release Squad", members: [], chat: { externalChatId: "oc_bound", name: "Bound group", connectorId: connector.id } } as any;
const groups = [
  { chatId: "oc_bound", name: "Bound group", bound: true },
  { chatId: "oc_alpha", name: "Alpha", bound: false },
  { chatId: "oc_beta", name: "Beta", bound: false },
  { chatId: "oc_design", name: "Design Ops", bound: false },
  { chatId: "oc_used", name: "Staging Alerts", bound: true, boundWorkstreamName: "Platform Infra" },
  { chatId: "oc_used2", name: "Zeta", bound: true, boundWorkstreamName: "Another stream" },
];

function Seed({ entries }: { entries: Array<[readonly unknown[], unknown]> }): null {
  const { queryClient } = useCore();
  for (const [key, value] of entries) queryClient.setQueryData(key, value);
  return null;
}

function render(element: React.ReactElement, entries: Array<[readonly unknown[], unknown]>) {
  return renderToStaticMarkup(<MemoryRouter><WebNavigationProvider><CoreProvider platform={platform} autoConnectWorkspaceEvents={false}><TooltipProvider><Seed entries={entries} />{element}</TooltipProvider></CoreProvider></WebNavigationProvider></MemoryRouter>);
}

describe("Workstream Lark group visibility", () => {
  test("groups the bound, available, and elsewhere sections with a filter", () => {
    const html = render(<WorkstreamLarkGroupPicker workstreamId={workstream.id} />, [
      [queryKeys.connectors.all, [connector]],
      [queryKeys.workstreams.detail(workstream.id), workstream],
      [connectorIdentityKeys.groups(connector.id), groups],
    ]);
    expect(html).toContain("Bound to this workstream · 1");
    expect(html).toContain("Available · 3");
    expect(html).toContain("Bound to other workstreams · 2");
    expect(html).toContain("Filter groups…");
    expect(html).not.toContain("No unbound groups");
  });

  test("renders available groups on the workspace card", () => {
    const html = render(<WorkstreamsLarkBlock workstreams={[workstream, { ...workstream, id: "ws-2", title: "Design Ops", chat: undefined }]} />, [
      [queryKeys.auth.me(), { kind: "user", role: "owner", signedIn: true }],
      [queryKeys.connectors.all, [connector]],
      [connectorIdentityKeys.groups(connector.id), groups],
    ]);
    expect(html).toContain("Available groups · 3");
    expect(html).toContain("Bind to…");
    expect(html).toContain("Alpha");
  });
});
