import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import type { ExecutionTarget, Project } from "@ton618/core";
import { Select, SelectItem, TooltipProvider } from "@ton618/ui";
import {
  ADD_PROJECT_VALUE,
  NoProjectsHint,
  ProjectPicker,
  ProjectPickerFooter,
  routeProjectPick,
} from "./project-picker";
import {
  formatUnavailableReason,
  isRepoProject,
  parseRepoSlug,
  projectScope,
  projectSecondaryContext,
  projectUnavailableReason,
} from "./project-picker-model";
import { ProjectPickerRow } from "./project-picker-row";

const MAC: ExecutionTarget = {
  id: "mac",
  nodeId: "n-mac",
  name: "MacBook Pro",
  kind: "local",
  status: "online",
  harnesses: [],
  createdAt: "2026-12-20T00:00:00Z",
  updatedAt: "2026-12-20T00:00:00Z",
};

const makeProject = (id: string, name: string, extra: Partial<Project> = {}): Project => ({
  id,
  name,
  targetId: "mac",
  cwd: `/Users/lee/dev/${name}`,
  createdAt: "2026-12-20T00:00:00Z",
  updatedAt: "2026-12-20T00:00:00Z",
  ...extra,
});

describe("project picker footer (TON-139)", () => {
  test("an open project picker ends with a separator and Add project", () => {
    const html = renderToStaticMarkup(
      <Select value="__none__" open>
        <SelectItem value="__none__">No project</SelectItem>
        <ProjectPickerFooter />
      </Select>,
    );
    const separator = html.indexOf('data-slot="select-separator"');
    const add = html.indexOf("Add project");
    expect(html.indexOf("No project")).toBeLessThan(separator);
    expect(separator).toBeGreaterThan(-1);
    expect(add).toBeGreaterThan(separator);
    expect(html).toContain('data-action="add-project"');
    expect(html).toContain("lucide-plus");
  });

  test("Add project opens the dialog and is never stored as the selection", () => {
    const picks: string[] = [];
    let adds = 0;
    const handlers = { onPick: (v: string) => picks.push(v), onAdd: () => (adds += 1) };
    routeProjectPick(ADD_PROJECT_VALUE, handlers);
    routeProjectPick("proj_1", handlers);
    routeProjectPick("__none__", handlers);
    routeProjectPick(null, handlers);
    expect(adds).toBe(1);
    expect(picks).toEqual(["proj_1", "__none__"]);
  });

  test("the empty-workspace hint is muted text with an Add project button", () => {
    const html = renderToStaticMarkup(<NoProjectsHint onAdd={() => {}} />);
    expect(html).toContain('data-slot="no-projects-hint"');
    expect(html).toContain("No projects yet");
    expect(html).toContain('<button type="button"');
    expect(html).toContain("Add project");
    expect(html).toContain("text-muted-foreground-2");
    // Restrained: no primary/blue or destructive colors.
    expect(html).not.toMatch(/text-(primary|destructive|blue)/);
  });
});

describe("project picker model & Capy row (TON-594)", () => {
  test("distinguishes Personal vs Workspace scope and repo vs folder projects", () => {
    const wsRepo = makeProject("p1", "story", {
      repoUrl: "https://github.com/acme/story.git",
    });
    const personalRepo = makeProject("p2", "story", {
      repoUrl: "git@github.com:lee/story.git",
      onlyUserId: "u-1",
    });
    const localFolder = makeProject("p3", "notes", {
      onlyUserId: "u-1",
      localFolder: true,
    });
    // Legacy shared local folder (migration 131): localFolder=true without onlyUserId is Workspace!
    const sharedFolder = makeProject("p4", "team-notes", {
      localFolder: true,
      runsOn: { anyDevice: false, devices: ["mac"], cloud: false, machines: false },
    });

    expect(projectScope(wsRepo)).toBe("workspace");
    expect(projectScope(personalRepo)).toBe("personal");
    expect(projectScope(localFolder)).toBe("personal");
    expect(projectScope(sharedFolder)).toBe("workspace");

    expect(isRepoProject(wsRepo)).toBe(true);
    expect(isRepoProject(personalRepo)).toBe(true);
    expect(isRepoProject(localFolder)).toBe(false);
    expect(isRepoProject(sharedFolder)).toBe(false);

    expect(parseRepoSlug(wsRepo.repoUrl)).toBe("acme/story");
    expect(parseRepoSlug(personalRepo.repoUrl)).toBe("lee/story");

    const targetsById = new Map([[MAC.id, MAC]]);
    expect(projectSecondaryContext(wsRepo, targetsById)).toBe("acme/story");
    expect(projectSecondaryContext(personalRepo, targetsById)).toBe("lee/story");
    expect(projectSecondaryContext(localFolder, targetsById)).toBe("MacBook Pro");
    expect(projectSecondaryContext(sharedFolder, targetsById)).toBe("MacBook Pro");

    // Cloud machine eligibility: personal repos and non-machine folders are unavailable.
    expect(projectUnavailableReason(personalRepo, { requireCloudMachine: true })).toBeTruthy();
    expect(projectUnavailableReason(sharedFolder, { requireCloudMachine: true })).toBeTruthy();
    expect(projectUnavailableReason({ ...wsRepo, runsOn: { anyDevice: true, cloud: true, machines: true } }, { requireCloudMachine: true })).toBeUndefined();
  });

  test("marks orphan or non-matching local folder projects unavailable with their exact reason", () => {
    const reason = "notes has no folder on a computer any more, so nothing can run in it";
    const orphan = makeProject("p-orphan", "notes", {
      targetId: "",
      onlyUserId: "u-1",
      runsOn: { anyDevice: false, cloud: false, machines: false, why: reason },
    });
    expect(projectUnavailableReason(orphan, { targets: [MAC], cloudEnabled: true })).toBe(reason);
    expect(formatUnavailableReason(reason)).toBe(`${reason}.`);

    const onOtherMac = makeProject("p-other", "notes", {
      targetId: "other-mac",
      onlyUserId: "u-1",
      runsOn: { anyDevice: false, devices: ["other-mac"], cloud: false, machines: false, why: "Only on Studio" },
    });
    expect(projectUnavailableReason(onOtherMac, { targets: [MAC], cloudEnabled: false })).toBe("Only on Studio");
    expect(projectUnavailableReason(onOtherMac, { targets: [MAC, { ...MAC, id: "other-mac" }], cloudEnabled: false })).toBeUndefined();

    const healthyRepo = makeProject("p-ok", "web", {
      repoUrl: "https://github.com/acme/web.git",
      runsOn: { anyDevice: true, cloud: true, machines: false },
    });
    expect(projectUnavailableReason(healthyRepo, { targets: [MAC], cloudEnabled: false })).toBeUndefined();
  });

  test("ProjectPickerRow renders Personal/Workspace badge and disabled + info icon when unavailable", () => {
    const broken = makeProject("p-broken", "ton618", {
      onlyUserId: "u-1",
      localFolder: true,
      runsOn: {
        anyDevice: false,
        cloud: false,
        machines: false,
        why: "ton618 has no folder on a computer any more, so nothing can run in it",
      },
    });
    const html = renderToStaticMarkup(
      <TooltipProvider>
        <ProjectPickerRow
          project={broken}
          selected={false}
          active={false}
          secondary="MacBook Pro"
          unavailableReason={broken.runsOn?.why}
          index={0}
          onSelect={() => {}}
          onHover={() => {}}
        />
      </TooltipProvider>,
    );
    expect(html).toContain('aria-disabled="true"');
    expect(html).toContain("opacity-50");
    expect(html).toContain("Personal");
    expect(html).toContain('data-slot="project-unavailable-info"');
    expect(html).toContain("lucide-info");
  });

  test("ProjectPicker trigger displays selected project scope badge and quiet info icon on selectedProblem", () => {
    const wsRepo = makeProject("p1", "story", {
      repoUrl: "https://github.com/acme/story.git",
    });
    const html = renderToStaticMarkup(
      <TooltipProvider>
        <ProjectPicker
          projects={[wsRepo]}
          value="p1"
          selectedProblem="story has no folder on a computer any more"
          onSelect={() => {}}
        />
      </TooltipProvider>,
    );
    expect(html).toContain("story");
    expect(html).toContain("Workspace");
    expect(html).toContain('data-slot="project-unavailable-info"');
  });
});
