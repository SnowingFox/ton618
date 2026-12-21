import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import {
  CoreProvider,
  queryKeys,
  useCore,
  type CaptainCard,
  type PlatformAdapter,
  type Project,
} from "@ton618/core";
import { Dialog } from "@ton618/ui";
import { NavigationProvider, type NavigationAdapter } from "../navigation";
import { CaptainForm, buildCreateCaptainInput, projectPickPatch } from "./captain-dialog";

const testPlatform: PlatformAdapter = {
  isDesktop: false,
  os: "web",
  apiBaseUrl: "http://127.0.0.1:0",
  wsBaseUrl: "ws://127.0.0.1:0",
  openExternal: () => {},
};

const testNav: NavigationAdapter = {
  pathname: "/fleet",
  searchParams: new URLSearchParams(),
  hash: "",
  push: () => {},
  replace: () => {},
  back: () => {},
  forward: () => {},
};

function SeedCache({
  captains,
  projects,
  children,
}: {
  captains: CaptainCard[];
  /** null = the projects query hasn't answered yet. */
  projects: Project[] | null;
  children: React.ReactNode;
}): React.JSX.Element {
  const { queryClient } = useCore();
  queryClient.setQueryData(queryKeys.captains.all, captains);
  if (projects) queryClient.setQueryData(queryKeys.projects.all, projects);
  queryClient.setQueryData(queryKeys.targets.all, []);
  queryClient.setQueryData(queryKeys.machines.all, []);
  queryClient.setQueryData(queryKeys.models.all, []);
  return React.createElement(React.Fragment, null, children);
}

function renderForm(
  captainId: string | null,
  captains: CaptainCard[] = [],
  projects: Project[] | null = [],
): string {
  const formEl = React.createElement(CaptainForm, { captainId });
  const dialogEl = React.createElement(Dialog, { open: true, children: formEl });
  const seedEl = React.createElement(SeedCache, { captains, projects, children: dialogEl });
  const navEl = React.createElement(NavigationProvider, { adapter: testNav, children: seedEl });
  return renderToStaticMarkup(
    React.createElement(CoreProvider, {
      platform: testPlatform,
      autoConnectWorkspaceEvents: false,
      children: navEl,
    }),
  );
}

const sampleCaptain: CaptainCard = {
  id: "cap_1",
  title: "CI Watch",
  captainDescription: "Keep CI green",
  captainAvatar: { kind: "pixel", value: "visor", background: "oklch(30% 0.004 286)" },
  targetId: "tgt_local",
  cwd: "/workspace/ton618",
  harness: "claude-code",
  modelKey: "claude-opus-4-6",
  routeId: "anthropic",
  effort: "high",
  status: "idle",
  createdAt: "2026-12-12T00:00:00Z",
  updatedAt: "2026-12-12T00:00:00Z",
  lastActivityAt: "2026-12-12T00:00:00Z",
  isCaptain: true,
  crewCount: 0,
  openCrewCount: 0,
  needsYou: false,
  botConfig: {
    maxConcurrentCrew: 4,
    branchPrefix: "ton618",
    prDefaultDraft: false,
    autoWakeOnCrewDone: true,
  },
};

describe("buildCreateCaptainInput", () => {
  test("passes undefined for soul and crewRules and omits initialMessage", () => {
    const input = buildCreateCaptainInput({
      name: "  CI Watch  ",
      description: "  Keep CI green  ",
      avatar: { kind: "pixel", value: "visor", background: "oklch(30% 0.004 286)" },
      projectId: "proj_1",
      targetId: "tgt_1",
      machineId: undefined,
      cwd: "/tmp/fallback",
      harness: "claude-code",
      modelKey: "claude-opus-4-6",
      routeId: "anthropic",
      effort: "high",
      fastMode: false,
      permissionMode: "bypassPermissions",
      botConfig: {
        maxConcurrentCrew: 4,
        branchPrefix: "ton618",
        prDefaultDraft: false,
        autoWakeOnCrewDone: true,
      },
    });

    expect(input.name).toBe("CI Watch");
    expect(input.description).toBe("Keep CI green");
    expect(input.cwd).toBeUndefined();
    expect(input.soul).toBeUndefined();
    expect(input.crewRules).toBeUndefined();
    expect(input.initialMessage).toBeUndefined();
    expect(input.botConfig).toEqual({
      maxConcurrentCrew: 4,
      branchPrefix: "ton618",
      prDefaultDraft: false,
      autoWakeOnCrewDone: true,
    });
  });
});

describe("CaptainForm", () => {
  test("Create mode shows visible header, hero, and only the 5 essential fields", () => {
    const html = renderForm(null);

    // Visible title and sr-only description (without the verbose blurb)
    expect(html).toContain('data-slot="captain-dialog-header"');
    expect(html).toContain("New Captain");
    expect(html).not.toContain('data-slot="dialog-title" class="sr-only"');
    expect(html).not.toContain("persistent coordinator with its own soul and memory");

    // Hero pixel avatar + clean name input
    expect(html).toContain('data-slot="captain-avatar"');
    expect(html).toContain('placeholder="Captain"');

    // Essential fields
    expect(html).toContain("Description");
    expect(html).toContain("What it&#x27;s for");
    expect(html).toContain('placeholder="e.g. Keep CI green and triage flaky tests"');
    expect(html).toContain("Project");
    expect(html).toContain("Runtime");
    // Cloud machines are operator-only (TON-204): no "New cloud machine" here.
    expect(html).not.toContain('aria-label="New cloud machine"');
    expect(html).toContain("Harness");
    expect(html).toContain("Model");
    expect(html).toContain("Create Captain");

    // Removed Create-mode clutter
    expect(html).not.toContain("SOUL.md");
    expect(html).not.toContain("CREW.md");
    expect(html).not.toContain("First message");
    expect(html).not.toContain("Crew &amp; Environment");
  });

  test("Edit mode preserves essential fields, collapsed Crew & Environment, and footer actions", () => {
    const html = renderForm("cap_1", [sampleCaptain]);

    expect(html).toContain("Edit Captain");
    expect(html).toContain('value="CI Watch"');
    expect(html).toContain("Keep CI green");

    // Crew & Environment exists and starts collapsed
    expect(html).toContain('data-slot="crew-environment-section"');
    expect(html).toContain("Crew &amp; Environment");
    expect(html).toContain('aria-expanded="false"');
    expect(html).toContain('class="ton-collapse-grid" data-open="false"');
    expect(html).toContain("Crew runtime");
    expect(html).toContain("Crew harness");
    expect(html).toContain("Crew model");
    expect(html).toContain("Max concurrent crew");
    expect(html).toContain("Branch prefix");
    expect(html).toContain("Draft PRs");
    expect(html).toContain("Auto-wake on crew finish");

    // Edit footer actions
    expect(html).toContain("Demote");
    expect(html).toContain("Archive");
    expect(html).toContain("Delete");
    expect(html).toContain("Save");

    // Still no raw SOUL.md / CREW.md / First message
    expect(html).not.toContain("SOUL.md");
    expect(html).not.toContain("CREW.md");
    expect(html).not.toContain("First message");
  });

  test("the footer has one solid primary submit and no redundant Cancel (× and Esc close)", () => {
    for (const html of [renderForm(null), renderForm("cap_1", [sampleCaptain])]) {
      const footer = html.slice(html.indexOf('data-slot="captain-dialog-footer"'));
      expect(footer.match(/data-variant="primary"/g)?.length).toBe(1);
      expect(footer).toMatch(/<button[^>]*type="submit"[^>]*data-variant="primary"|<button[^>]*data-variant="primary"[^>]*type="submit"/);
      expect(footer).not.toMatch(/>Cancel</);
    }
  });
});

const sampleProject: Project = {
  id: "proj_api",
  name: "api",
  cwd: "",
  targetId: "tgt_box",
  defaultHarness: "codex",
  createdAt: "2026-12-15T00:00:00Z",
  updatedAt: "2026-12-15T00:00:00Z",
} as Project;

describe("Project row guidance (TON-139)", () => {
  test("an empty workspace shows the muted 'No projects yet · Add project' hint", () => {
    const html = renderForm(null, [], []);
    expect(html).toContain('data-slot="no-projects-hint"');
    expect(html).toContain("No projects yet");
    expect(html).toContain("Add project");
    // "No project" stays the selected, valid choice.
    expect(html).toContain("No project");
  });

  test("no hint once the workspace has a project, or while projects are still loading", () => {
    expect(renderForm(null, [], [sampleProject])).not.toContain("no-projects-hint");
    expect(renderForm(null, [], null)).not.toContain("no-projects-hint");
  });

  test("Edit Captain gets the same hint", () => {
    expect(renderForm("cap_1", [sampleCaptain], [])).toContain('data-slot="no-projects-hint"');
  });

  test("a created project is selected with its harness and runtime, like picking it", () => {
    expect(
      projectPickPatch(sampleProject, sampleProject.id, { isEdit: false, runtimeTouched: false }),
    ).toEqual({ projectId: "proj_api", harness: "codex", runtimeTargetId: "tgt_box" });
    // A runtime the user picked by hand, or an edited captain's runtime, is kept.
    expect(
      projectPickPatch(sampleProject, sampleProject.id, { isEdit: false, runtimeTouched: true })
        .runtimeTargetId,
    ).toBeUndefined();
    expect(
      projectPickPatch(sampleProject, sampleProject.id, { isEdit: true, runtimeTouched: false })
        .runtimeTargetId,
    ).toBeUndefined();
    // A cloud project (no device) leaves the runtime alone.
    expect(
      projectPickPatch({ ...sampleProject, targetId: "" }, sampleProject.id, {
        isEdit: false,
        runtimeTouched: false,
      }),
    ).toEqual({ projectId: "proj_api", harness: "codex", runtimeTargetId: undefined });
  });
});
