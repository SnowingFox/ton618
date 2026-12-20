import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import {
  CoreProvider,
  createDefaultQueryClient,
  type Connector,
  type ExecutionTarget,
  type PlatformAdapter,
} from "@ton618/core";
import { CloneToStep, CreateStep } from "./new-project-create-steps";
import { PrimaryButton } from "./new-project-palette";
import { LarkBoundGroupSection } from "../settings/connectors/lark-bound-group";

const PLATFORM: PlatformAdapter = {
  isDesktop: false,
  os: "web",
  apiBaseUrl: "http://127.0.0.1:1",
  wsBaseUrl: "ws://127.0.0.1:1",
  openExternal: () => undefined,
};

const TARGET: ExecutionTarget = {
  id: "tgt-1",
  nodeId: "node-1",
  name: "MacBook",
  kind: "local",
  status: "online",
  harnesses: [],
  createdAt: "2026-12-20T00:00:00Z",
  updatedAt: "2026-12-20T00:00:00Z",
};

function renderWithCore(element: React.ReactElement): string {
  const qc = createDefaultQueryClient();
  return renderToStaticMarkup(
    <CoreProvider platform={PLATFORM} queryClient={qc} autoConnectWorkspaceEvents={false}>
      {element}
    </CoreProvider>,
  );
}

describe("CLAUDE.md DotGridLoader compliance (TON-307)", () => {
  test("NewProjectDialog steps and PrimaryButton render DotGridLoader without radial spinners", () => {
    const cloneHtml = renderWithCore(
      <CloneToStep
        projectName="ton618"
        target={TARGET}
        path="~/.ton618/workbench/ton618"
        pending
        onPathChange={() => undefined}
        onSubmit={() => undefined}
        onBack={() => undefined}
      />,
    );
    expect(cloneHtml).toContain('data-slot="dot-grid-loader"');
    expect(cloneHtml).not.toContain('data-slot="spinning-loader"');
    expect(cloneHtml).not.toContain("animate-spin");

    const createHtml = renderWithCore(
      <CreateStep
        draft={{ source: "empty", name: "demo", nameTouched: true, targetId: TARGET.id }}
        target={TARGET}
        pending
        onNameChange={() => undefined}
        onChangeLocation={() => undefined}
        onChangeBranch={() => undefined}
        onSubmit={() => undefined}
        onBack={() => undefined}
      />,
    );
    expect(createHtml).toContain('data-slot="dot-grid-loader"');
    expect(createHtml).not.toContain('data-slot="spinning-loader"');
    expect(createHtml).not.toContain("animate-spin");

    const primaryHtml = renderToStaticMarkup(
      <PrimaryButton pending onClick={() => undefined}>
        Create demo
      </PrimaryButton>,
    );
    expect(primaryHtml).toContain('data-slot="dot-grid-loader"');
    expect(primaryHtml).not.toContain('data-slot="spinning-loader"');
  });

  test("LarkBoundGroupSection uses DotGridLoader rather than animate-spin while refreshing", () => {
    const connector: Connector = {
      id: "conn-1",
      botId: "ws-1",
      kind: "lark",
      name: "Workstream bot",
      enabled: true,
      status: "connected",
      canManage: true,
      lark: { appId: "cli_123", domain: "feishu", boundGroupId: "oc_123456", boundGroupName: "Team" },
      createdAt: "2026-12-20T00:00:00Z",
      updatedAt: "2026-12-20T00:00:00Z",
    };

    const html = renderWithCore(<LarkBoundGroupSection connector={connector} />);
    expect(html).not.toContain("animate-spin");
  });
});
