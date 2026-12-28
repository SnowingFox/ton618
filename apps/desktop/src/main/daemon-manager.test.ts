import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { DaemonManager } from "./daemon-manager";
import {
  DaemonServiceController,
  EXIT_PAIRED_ELSEWHERE,
  type ExecFileLike,
} from "./daemon-service";

function makeCliStatusReport(over: Record<string, unknown> = {}): string {
  return JSON.stringify({
    paired: true,
    server: "https://ton618.ai-skills.sh",
    nodeId: "node-other-user",
    managedBy: "cli",
    configPath: "/Users/someone/.ton618/daemon.json",
    service: "launchd",
    serviceStatus: { installed: true, enabled: true, running: true, pid: 4242 },
    daemon: {
      pid: 4242,
      nodeId: "node-other-user",
      server: "https://ton618.ai-skills.sh",
      connected: true,
    },
    ...over,
  });
}

function fakeService(
  responses: Array<{ code: number; stdout?: string; stderr?: string }>,
): { service: DaemonServiceController; commands: string[][] } {
  const commands: string[][] = [];
  const exec: ExecFileLike = async (_file, args) => {
    commands.push(args);
    const next = responses.shift() ?? { code: 0, stdout: "" };
    return { code: next.code, stdout: next.stdout ?? "", stderr: next.stderr ?? "" };
  };
  return {
    service: new DaemonServiceController({
      findBinary: () => "/fake/ton618-daemon",
      exec,
    }),
    commands,
  };
}

describe("DaemonManager canAdopt enforcement (TON-308)", () => {
  it("refuses to adopt another user's CLI daemon on EXIT_PAIRED_ELSEWHERE when canAdopt returns false", async () => {
    const { service } = fakeService([
      { code: EXIT_PAIRED_ELSEWHERE, stderr: "already paired with https://ton618.ai-skills.sh" },
      { code: 0, stdout: makeCliStatusReport({ nodeId: "node-alice" }) },
    ]);

    const dm = new DaemonManager("wss://ton618.ai-skills.sh/ws/nodes", {
      service,
      serviceAllowed: () => true,
      // No binary for child fallback so start() returns cleanly without spawning a real process.
      findBinary: () => null,
    });

    const checkedNodeIds: string[] = [];
    const status = await dm.connectRemote(
      "wss://ton618.ai-skills.sh/ws/nodes",
      "ton_nt_bob",
      {
        nodeId: "node-bob",
        canAdopt: async (nodeId) => {
          checkedNodeIds.push(nodeId);
          return false;
        },
      },
    );

    assert.deepEqual(checkedNodeIds, ["node-alice"]);
    assert.equal(dm.isServiceMode(), false);
    assert.notEqual(status.nodeId, "node-alice");
    assert.equal(status.connected, false);
    await dm.stop();
  });

  it("fails closed on EXIT_PAIRED_ELSEWHERE and direct adoptExisting when canAdopt is omitted", async () => {
    const { service, commands } = fakeService([
      { code: EXIT_PAIRED_ELSEWHERE, stderr: "already paired" },
      { code: 0, stdout: makeCliStatusReport({ nodeId: "node-alice" }) },
    ]);

    const dm = new DaemonManager("wss://ton618.ai-skills.sh/ws/nodes", {
      service,
      serviceAllowed: () => true,
      findBinary: () => null,
    });

    await dm.connectRemote("wss://ton618.ai-skills.sh/ws/nodes", "ton_nt_bob", {
      nodeId: "node-bob",
    });
    assert.equal(dm.isServiceMode(), false);
    // Must not even query service status to adopt when canAdopt is absent.
    assert.equal(commands.length, 1);

    const directAdopted = await dm.adoptExisting("wss://ton618.ai-skills.sh/ws/nodes");
    assert.equal(directAdopted, null);
    assert.equal(dm.isServiceMode(), false);
    await dm.stop();
  });

  it("adopts the CLI daemon on EXIT_PAIRED_ELSEWHERE when canAdopt confirms ownership", async () => {
    const reportJson = makeCliStatusReport({
      nodeId: "node-bob-cli",
      daemon: { pid: 5150, nodeId: "node-bob-cli", server: "https://ton618.ai-skills.sh", connected: true },
    });
    const { service } = fakeService([
      { code: EXIT_PAIRED_ELSEWHERE, stderr: "already paired" },
      { code: 0, stdout: reportJson },
      { code: 0, stdout: reportJson },
    ]);

    const dm = new DaemonManager("wss://ton618.ai-skills.sh/ws/nodes", {
      service,
      serviceAllowed: () => true,
      findBinary: () => null,
    });

    const status = await dm.connectRemote(
      "wss://ton618.ai-skills.sh/ws/nodes",
      "ton_nt_bob",
      {
        nodeId: "node-bob-desktop",
        canAdopt: async (nodeId) => nodeId === "node-bob-cli",
      },
    );

    assert.equal(dm.isServiceMode(), true);
    assert.equal(status.connected, true);
    assert.equal(status.nodeId, "node-bob-cli");
    await dm.stop();
  });

  it("scopes stopService and removeService to the desktop's active server without touching other servers", async () => {
    const reportJson = makeCliStatusReport({
      server: "https://beta.example",
      nodeId: "node-beta-desktop",
      managedBy: "desktop",
      daemon: { pid: 6160, nodeId: "node-beta-desktop", server: "https://beta.example", connected: true },
    });
    const { service, commands } = fakeService([
      { code: 0, stdout: reportJson }, // install
      { code: 0, stdout: reportJson }, // status in stopService
      { code: 0 }, // stop
      { code: 0, stdout: reportJson }, // status in removeService
      { code: 0 }, // uninstall
    ]);

    const dm = new DaemonManager("ws://127.0.0.1:8618/ws/nodes", {
      service,
      serviceAllowed: () => true,
      findBinary: () => null,
    });

    await dm.connectRemote("wss://beta.example/ws/nodes", "ton_nt_beta", { nodeId: "node-beta-desktop" });
    await dm.stopService();
    await dm.removeService("https://beta.example");

    assert.deepEqual(commands[1], ["status", "--json", "--server", "https://beta.example"]);
    assert.deepEqual(commands[2], ["stop", "--server", "https://beta.example"]);
    assert.deepEqual(commands[3], ["status", "--json", "--server", "https://beta.example"]);
    assert.deepEqual(commands[4], ["uninstall", "--server", "https://beta.example"]);
    await dm.stop();
  });

  it("refuses to stop or uninstall when status reports a different server than requested", async () => {
    const alphaReport = makeCliStatusReport({
      server: "https://alpha.example",
      nodeId: "node-alpha-desktop",
      managedBy: "desktop",
      daemon: { pid: 7170, nodeId: "node-alpha-desktop", server: "https://alpha.example", connected: true },
    });
    const { service, commands } = fakeService([
      { code: 0, stdout: alphaReport }, // status in stopService
      { code: 0, stdout: alphaReport }, // status in removeService
    ]);

    const dm = new DaemonManager("ws://127.0.0.1:8618/ws/nodes", {
      service,
      serviceAllowed: () => true,
      findBinary: () => null,
    });

    await dm.stopService("https://beta.example");
    await dm.removeService("https://beta.example");

    assert.deepEqual(commands, [
      ["status", "--json", "--server", "https://beta.example"],
      ["status", "--json", "--server", "https://beta.example"],
    ]);
    await dm.stop();
  });
});
