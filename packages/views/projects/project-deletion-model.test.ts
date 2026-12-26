import { expect, test } from "bun:test";
import { whatGoesWithProject } from "./project-deletion-model";

const allowed = { allowed: true, issues: 0, automations: 0 };
const ALL = "Its issues, automations and settings are deleted for everyone, and so are copies of its files and cloud work on the server.";
const STAYS = "Threads, issues of a workstream and files on computers stay.";

test("the question before a deletion always names everything that goes (TON-526)", () => {
  // Nothing known, nothing in it, or a refusal: never that there is nothing.
  for (const now of [undefined, allowed, { ...allowed, allowed: false, issues: 3 }]) expect(whatGoesWithProject(now, undefined)).toBe(`${ALL} ${STAYS}`);
  expect(whatGoesWithProject({ ...allowed, issues: 1 }, undefined)).toBe(`${ALL} Right now that includes 1 issue. ${STAYS}`);
  expect(whatGoesWithProject({ ...allowed, issues: 3, automations: 2 }, 7 * 86_400)).toBe(
    `${ALL} Right now that includes 3 issues and 2 automations. ${STAYS} Cloud sandboxes of its threads are paused and kept at least 7 days after their last use.`);
});
