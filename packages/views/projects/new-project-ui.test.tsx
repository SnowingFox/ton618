import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import {
  CoreProvider,
  createDefaultQueryClient,
  type Connector,
  type ExecutionTarget,
  type PlatformAdapter,
  type Project,
} from "@ton618/core";
import { TooltipProvider } from "@ton618/ui";
import { CloneToStep } from "./clone-to-step";
import { PrimaryButton } from "./new-project-palette";
import { ProjectDrawer } from "./project-drawer";
import { ProjectRow } from "./project-row";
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
  test("CloneToStep and PrimaryButton render DotGridLoader without radial spinners", () => {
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

describe("a local folder in the list (TON-537)", () => {
  const base = { id: "p", name: "binance", targetId: "tgt-1", cwd: "/Users/alex/dev/binance", createdAt: "2026-12-21T00:00:00Z", updatedAt: "2026-12-21T00:00:00Z", locations: [{ targetId: "tgt-1", path: "/Users/alex/dev/binance", primary: true }] };
  const folder = { ...base, onlyUserId: "u", localFolder: true as const, runsOn: { anyDevice: false, devices: ["tgt-1"], cloud: false, machines: false } };
  const actions = { onOpen: () => undefined, onNewThread: () => undefined, onTogglePin: () => undefined, onAddMachine: () => undefined };
  const row = (project: Project, offline = false) => renderWithCore(<ProjectRow project={project} pinned={false} targetName={() => "MacBook"} offline={offline} onSelect={() => undefined} actions={actions} />);
  const drawer = (project: Project) => renderWithCore(<TooltipProvider><ProjectDrawer project={project} pinned={false} targetsById={new Map([[TARGET.id, TARGET]])} actions={actions} onClose={() => undefined} /></TooltipProvider>);

  test("its computer and path, and Offline when that can't be reached", () => {
    expect(row(folder)).toContain("MacBook · ~/dev/binance");
    expect(row(folder)).not.toContain("Offline");
    expect(row(folder, true)).toContain("Offline");
  });

  test("its drawer offers no cloud, no other computer and no sharing", () => {
    const html = drawer(folder);
    expect(html).toContain("MacBook");
    for (const none of ["Cloud", "Add a machine", "Share with the workspace"]) expect(html).not.toContain(none);
    const repository = drawer({ ...base, onlyUserId: "u", shareable: true, repoUrl: "https://github.com/acme/web.git", runsOn: { anyDevice: true, cloud: true, machines: false } });
    for (const some of ["Add a machine", "Share with the workspace"]) expect(repository).toContain(some);
  });
});
