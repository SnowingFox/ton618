import { describe, expect, test } from "bun:test";
import type { ExecutionTarget, Project } from "@ton618/core";
import { CLOUD_AUTO_TARGET_ID } from "../common/cloud-target";
import { newThreadVisibility, pickedProject, startPlace } from "./project-access-model";

test("threads in one person's project are private whatever is chosen", () => {
  const team = { allowPrivateThreads: true, defaultThreadVisibility: "workspace" };
  expect(newThreadVisibility({ onlyUserId: "ada" }, team, "workspace")).toBe("private");
  expect(newThreadVisibility({}, team, null)).toBe("workspace");
  expect(newThreadVisibility({}, team, "private")).toBe("private");
  expect(newThreadVisibility(null, { ...team, defaultThreadVisibility: "private" }, null)).toBe("private");
  expect(newThreadVisibility(null, { ...team, allowPrivateThreads: false }, "private")).toBe("workspace");
});

describe("startPlace", () => {
  const mac = { id: "mac", isDefault: true } as ExecutionTarget, linux = { id: "linux" } as ExecutionTarget;
  const why = "Notes runs only on its device";
  const project = (runsOn: Project["runsOn"], targetId = "mac") => ({ id: "p", targetId, onlyUserId: "ada", runsOn }) as Project;
  const onMac = project({ anyDevice: false, devices: ["mac"], cloud: false, machines: false, why });
  const start = (more: Partial<Parameters<typeof startPlace>[0]>) =>
    startPlace({ project: null, choice: null, devices: [linux, mac], cloudEnabled: true, ...more });

  test("a default fits the project", () => {
    expect(start({})).toEqual({ onCloud: true, chosen: false, problem: undefined });
    expect(start({ project: onMac })).toMatchObject({ onCloud: false, target: mac, chosen: false, problem: undefined });
    expect(start({ cloudEnabled: false }).target).toBe(mac);
    expect(start({ cloudEnabled: false, project: { id: "p", targetId: "linux" } as Project }).target).toBe(linux);
    expect(start({ projectKnown: false }).onCloud).toBe(false); // it may be one that stays on its device
  });

  test("a choice that doesn't fit is kept and says why", () => {
    expect(start({ project: onMac, choice: "linux" })).toEqual({ onCloud: false, target: linux, chosen: true, problem: why });
    expect(start({ project: onMac, choice: CLOUD_AUTO_TARGET_ID })).toEqual({ onCloud: true, chosen: false, problem: why });
    expect(start({ project: onMac, choice: "mac" }).problem).toBeUndefined();
    expect(start({ choice: "linux" }).problem).toBeUndefined();
  });

  test("what isn't known yet is waited for, and only when it matters", () => {
    const loading = { loading: true, onCloud: false, chosen: false };
    expect(start({ devices: undefined, choice: "linux" })).toEqual(loading); // not the cloud instead
    expect(start({ devices: undefined, project: onMac })).toEqual(loading);
    expect(start({ devices: undefined }).onCloud).toBe(true);
    expect(start({ cloudEnabled: undefined })).toEqual(loading);
    expect(start({ cloudEnabled: undefined, project: onMac, choice: CLOUD_AUTO_TARGET_ID })).toEqual(loading);
    expect(start({ cloudEnabled: undefined, project: onMac, choice: "linux" })).toMatchObject({ target: linux, problem: why });
    expect(start({ cloudEnabled: undefined, project: onMac })).toMatchObject({ target: mac, problem: undefined });
  });

  test("a device that is gone counts as no choice", () => {
    expect(start({ project: onMac, choice: "sold" })).toMatchObject({ target: mac, problem: undefined });
  });

  test("a project whose device was removed runs nowhere, and says so", () => {
    const orphan = project({ anyDevice: false, cloud: false, machines: false, why: "Its device was removed" }, "");
    for (const choice of [null, "mac", CLOUD_AUTO_TARGET_ID]) expect(start({ project: orphan, choice }).problem).toBe("Its device was removed");
    expect(start({ project: orphan, devices: [] }).problem).toBe("Its device was removed");
  });
});

test("a picked project that isn't known is not \"No project\"", () => {
  const web = { id: "p", name: "web" } as never;
  expect(pickedProject(null, { data: undefined, isFetching: true }).state).toBe("none");
  expect(pickedProject("p", { data: undefined, isFetching: true })).toEqual({ project: null, state: "loading" });
  expect(pickedProject("p", { data: [], isFetching: true }).state).toBe("loading"); // just created, the list comes again
  expect(pickedProject("p", { data: [web], isFetching: true })).toEqual({ project: web, state: "ready" });
  expect(pickedProject("p", { data: [], isFetching: false }).state).toBe("gone");
  expect(pickedProject("p", { data: undefined, isFetching: false }).state).toBe("gone"); // it couldn't be loaded
});
