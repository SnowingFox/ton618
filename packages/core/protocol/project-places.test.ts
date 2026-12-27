import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { isLocalFolder, projectPlaceProblem, type ProjectPlace } from "./project-places";

// The server decides (protocol.Project.Places, TON-369); this only reads its answer.
describe("projectPlaceProblem", () => {
  const why = "Notes runs only on its device";
  const places: Record<string, ProjectPlace> = {
    mac: { id: "mac" },
    linux: { id: "linux" },
    machine: { id: "vm", machineId: "m" },
    hosted: { id: "tgt-cloud-ws", kind: "cloud" },
    cloud: "cloud",
  };
  const refused = (project: Parameters<typeof projectPlaceProblem>[0]) =>
    Object.keys(places).filter((name) => projectPlaceProblem(project, places[name]!) !== undefined);

  it("only its own device", () => {
    const project = { onlyUserId: "ada", runsOn: { anyDevice: false, devices: ["mac"], cloud: false, machines: false, why } };
    assert.deepEqual(refused(project), ["linux", "machine", "hosted", "cloud"]);
    assert.equal(projectPlaceProblem(project, "cloud"), why);
    assert.equal(projectPlaceProblem(project, {}), why); // any other computer
  });

  it("everywhere but the machines everybody sees", () => {
    assert.deepEqual(refused({ onlyUserId: "ada", runsOn: { anyDevice: true, cloud: true, machines: false, why } }), ["machine"]);
  });

  it("nowhere, after its device was removed", () => {
    assert.deepEqual(refused({ onlyUserId: "ada", runsOn: { anyDevice: false, cloud: false, machines: false, why } }), Object.keys(places));
  });

  it("a shared project, no project, and a server that doesn't say", () => {
    assert.deepEqual(refused({ runsOn: { anyDevice: true, cloud: true, machines: true } }), []);
    assert.deepEqual(refused(null), []);
    assert.deepEqual(refused({}), []);
    assert.deepEqual(refused({ onlyUserId: "ada" }), Object.keys(places)); // unknown is never allowed
  });
});

describe("isLocalFolder", () => {
  const onlyHere = { anyDevice: false, devices: ["mac"], cloud: false, machines: false };

  it("is what the server says, also for a project that others see", () => {
    assert.equal(isLocalFolder({ localFolder: true, runsOn: onlyHere }), true);
    assert.equal(isLocalFolder({ onlyUserId: "ada", runsOn: { anyDevice: true, cloud: true, machines: false } }), false);
  });

  it("goes by the places with a server from before the field", () => {
    assert.equal(isLocalFolder({ onlyUserId: "ada", runsOn: onlyHere }), true);
    assert.equal(isLocalFolder({ runsOn: { anyDevice: true, cloud: true, machines: true } }), false);
    assert.equal(isLocalFolder({}), false);
  });
});
