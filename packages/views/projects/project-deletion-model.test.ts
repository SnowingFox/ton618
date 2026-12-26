import { expect, test } from "bun:test";
import { whatGoesWithProject } from "./project-deletion-model";

const allowed = { allowed: true, threads: 0, issues: 0, automations: 0 };

test("the question before a deletion says what goes and what stays (TON-526)", () => {
  expect(whatGoesWithProject(allowed)).toBe("Its settings are deleted for everyone. It has no issues or automations. Files on computers stay.");
  expect(whatGoesWithProject({ ...allowed, threads: 1, issues: 1 })).toBe(
    "Its settings and 1 issue are deleted for everyone. Its thread stays, without a project, and a cloud sandbox of it is paused and kept for some days. Files on computers stay.");
  expect(whatGoesWithProject({ ...allowed, threads: 2, issues: 3, automations: 1 })).toBe(
    "Its settings, 3 issues and 1 automation are deleted for everyone. Its 2 threads stay, without a project, and their cloud sandboxes are paused and kept for some days. Files on computers stay.");
  // An older server, or no answer yet: nothing is left out.
  for (const unknown of [undefined, { ...allowed, allowed: false }]) expect(whatGoesWithProject(unknown)).toContain("issues, automations and settings are deleted for everyone");
});
