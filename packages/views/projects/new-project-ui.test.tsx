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
import { TooltipProvider } from "@ton618/ui";
import { CloneToStep, CreateStep } from "./new-project-create-steps";
import { GitUrlStep } from "./new-project-git-url-step";
import { userCloudReadinessForProject } from "./new-project-model";
import { PaletteFooter, PaletteInput, PrimaryButton } from "./new-project-palette";
import { ProjectRow } from "./projects-page";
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

describe("Machine-free GitUrlStep (TON-323)", () => {
  const renderGitUrlStep = (props: Partial<React.ComponentProps<typeof GitUrlStep>>) =>
    renderWithCore(
      <GitUrlStep
        value="https://git.example.org/acme/service.git"
        name=""
        onChange={() => undefined}
        onNameChange={() => undefined}
        onCreate={() => undefined}
        onBack={() => undefined}
        inputSlot={PaletteInput}
        footerSlot={({ hints, action }) => <PaletteFooter hints={hints} action={action} />}
        {...props}
      />,
    );

  test("probed ok shows detected branch, clickable Create button, and no machine destination prompt", () => {
    const html = renderGitUrlStep({
      initialProbe: {
        status: "ok",
        host: "git.example.org",
        hostKind: "generic",
        repoName: "service",
        repoPath: "acme/service",
        defaultBranch: "main",
        hasSavedToken: false,
        message: "Repository reachable · default branch main",
      },
    });
    expect(html).toContain('data-slot="git-url-probe-status"');
    expect(html).toContain('data-status="ok"');
    expect(html).toContain("Repository reachable");
    expect(html).toContain("main");
    expect(html).toContain('data-slot="git-url-create-button"');
    expect(html).toContain("Create service");
    expect(html).not.toContain("Next: pick destination");
    expect(html).not.toContain("animate-spin");
  });

  test("probed auth_required renders inline token guide with Plain HTTPS Git default and explicit cloud opt-in off", () => {
    const html = renderGitUrlStep({
      initialProbe: {
        status: "auth_required",
        host: "git.example.org",
        hostKind: "generic",
        repoName: "service",
        repoPath: "acme/service",
        hasSavedToken: false,
        message: "Authentication is required for git.example.org.",
      },
    });
    expect(html).toContain('data-slot="git-url-cred-guide"');
    expect(html).toContain("Configure token for git.example.org");
    expect(html).toContain("Plain HTTPS Git");
    expect(html).toContain("Allow in cloud machines");
    expect(html).toContain("Save &amp; verify");
    expect(html).toContain("Create anyway");
  });

  test("probed blocked_host shows allowlist snippet ONLY when allowlistEligible is true (L4)", () => {
    const eligibleHtml = renderGitUrlStep({
      initialProbe: {
        status: "blocked_host",
        host: "git.internal.example",
        hostKind: "generic",
        repoName: "service",
        hasSavedToken: false,
        allowlistEligible: true,
        message: "git.internal.example resolves to a private network address.",
      },
    });
    expect(eligibleHtml).toContain('data-status="blocked_host"');
    expect(eligibleHtml).toContain("TON618_GIT_HOST_ALLOW_PRIVATE_HOSTS=git.internal.example");
    expect(eligibleHtml).toContain("Create anyway");

    const permanentHtml = renderGitUrlStep({
      initialProbe: {
        status: "blocked_host",
        host: "127.0.0.1",
        hostKind: "generic",
        repoName: "service",
        hasSavedToken: false,
        allowlistEligible: false,
        message: "127.0.0.1 resolves to a loopback address that is permanently blocked.",
      },
    });
    expect(permanentHtml).toContain('data-status="blocked_host"');
    expect(permanentHtml).not.toContain("TON618_GIT_HOST_ALLOW_PRIVATE_HOSTS");
  });

  test("M4: unprobed URL shows Check & continue and embedded credentials are rejected locally", () => {
    const unprobedHtml = renderGitUrlStep({});
    expect(unprobedHtml).toContain("Check &amp; continue");
    expect(unprobedHtml).not.toContain("Create service");

    const credUrlHtml = renderGitUrlStep({
      value: "https://alice:secret@git.example.org/acme/service.git",
    });
    expect(credUrlHtml).toContain('data-slot="git-url-validation-message"');
    expect(credUrlHtml).toContain("embedded credentials");
    expect(credUrlHtml).not.toContain('data-slot="git-url-probe-status"');
  });

  test("M5: ok probe with device-only token (cloudReady=false) surfaces explicit Cloud opt-in notice", () => {
    const html = renderGitUrlStep({
      initialProbe: {
        status: "ok",
        host: "git.example.org",
        hostKind: "generic",
        repoName: "service",
        hasSavedToken: true,
        tokenAllowsSandbox: false,
        cloudReady: false,
        message: "Repository reachable",
      },
    });
    expect(html).toContain('data-slot="git-url-device-only-notice"');
    expect(html).toContain("Enable for Cloud");
  });

  test("probed unsupported_ssh offers one-click Use HTTPS URL plus clickable Create", () => {
    const html = renderGitUrlStep({
      value: "git@git.example.org:acme/service.git",
      initialProbe: {
        status: "unsupported_ssh",
        host: "git.example.org",
        hostKind: "generic",
        repoName: "service",
        httpsUrl: "https://git.example.org/acme/service.git",
        hasSavedToken: false,
        message: "Server-side probing uses HTTPS.",
      },
    });
    expect(html).toContain('data-status="unsupported_ssh"');
    expect(html).toContain("Use HTTPS URL");
    expect(html).toContain("Create service");
  });

  test("M5b: ProjectRow renders Devices only and omits Cloud in both row and expanded Machines when allowSandbox is false", () => {
    const project = {
      id: "proj-priv",
      workspaceId: "ws-1",
      name: "private-api",
      slug: "private-api",
      targetId: "",
      cwd: "",
      repoUrl: "https://git.example.org/acme/private-api.git",
      machineCheckoutPath: "/workspace/private-api",
      createdAt: "2026-12-21T00:00:00Z",
      updatedAt: "2026-12-21T00:00:00Z",
    };
    const deniedReadiness = userCloudReadinessForProject(project, [
      { host: "git.example.org", allowSandbox: false },
    ]);
    expect(deniedReadiness).toBe(false);

    const deniedHtml = renderWithCore(
      <TooltipProvider>
        <ProjectRow
          project={project}
          cloudReady={deniedReadiness}
          pinned={false}
          targetsById={new Map()}
          expanded
          onToggle={() => undefined}
          onOpen={() => undefined}
          onTogglePin={() => undefined}
          onAddMachine={() => undefined}
        />
      </TooltipProvider>,
    );
    expect(deniedHtml).toContain("Devices only");
    expect(deniedHtml).not.toContain(">Cloud<");
    expect(deniedHtml).not.toContain("/workspace/private-api");

    const normalHtml = renderWithCore(
      <TooltipProvider>
        <ProjectRow
          project={project}
          cloudReady={undefined}
          pinned={false}
          targetsById={new Map()}
          expanded
          onToggle={() => undefined}
          onOpen={() => undefined}
          onTogglePin={() => undefined}
          onAddMachine={() => undefined}
        />
      </TooltipProvider>,
    );
    expect(normalHtml).toContain(">Cloud<");
  });
});
