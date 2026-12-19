import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { Select, SelectItem } from "@galaxia/ui";
import {
  ADD_PROJECT_VALUE,
  NoProjectsHint,
  ProjectPickerFooter,
  routeProjectPick,
} from "./project-picker";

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
