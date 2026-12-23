import { describe, expect, test } from "bun:test";
import type { MemberProject, Project } from "@ton618/core";
import { matchesMemberProject, matchesProject, orderProjects, projectSections, projectSourceText } from "./projects-list-model";

const project = (id: string, more: Partial<Project> = {}) =>
  ({ id, name: id, targetId: "mac", cwd: `/w/${id}`, createdAt: "", updatedAt: "", sortOrder: 1, ...more }) as Project;
const mine = project("mine", { onlyUserId: "u" });
const ours = project("ours", { repoUrl: "https://github.com/acme/ours.git", sortOrder: 2 });
const noas: MemberProject = { id: "m", name: "game", person: { userId: "noa", name: "Noa Weiss" }, machine: "Laptop", lastUsedAt: "" };

describe("the Projects page's sections (TON-408)", () => {
  const ids = (scope: Parameters<typeof projectSections>[2]) => {
    const s = projectSections([mine, ours], [noas], scope);
    return [s.yours, s.workspace, s.members].map((l) => l.map((p) => p.id).join());
  };
  test("yours, the workspace's and other members' are apart", () => {
    expect(ids("All")).toEqual(["mine", "ours", "m"]);
    expect(ids("Your projects")).toEqual(["mine", "", ""]);
    expect(ids("Workspace")).toEqual(["", "ours", ""]);
    expect(ids("Members")).toEqual(["", "", "m"]);
  });

  test("search finds a machine, a folder and a person", () => {
    const name = (id: string) => (id === "mac" ? "MacBook" : undefined);
    expect(matchesProject(ours, "macb", name)).toBe(true);
    expect(matchesProject(ours, "acme/ours", name)).toBe(true);
    expect(matchesProject(ours, "linux", name)).toBe(false);
    expect(matchesMemberProject(noas, "noa")).toBe(true);
    expect(matchesMemberProject(noas, "sam")).toBe(false);
  });

  test("pinned first, then the stable order", () => {
    expect(orderProjects([mine, ours], new Set(["ours"])).map((p) => p.id)).toEqual(["ours", "mine"]);
  });

  test("several folders", () => {
    const folder = (id: string, primary: boolean) => ({ id, name: id, primary, paths: [] });
    const folders = [folder("a", true), folder("b", false)];
    expect(projectSourceText(project("x", { folders }))).toBe("2 folders");
    expect(projectSourceText({ ...ours, folders })).toBe("acme/ours + 1 folder");
    expect(projectSourceText(ours)).toBe("acme/ours");
  });
});
