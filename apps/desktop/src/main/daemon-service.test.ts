import assert from "node:assert/strict";
import { describe, it } from "node:test";
import {
  DaemonServiceController,
  EXIT_PAIRED_ELSEWHERE,
  httpServerUrl,
  parseReport,
  sameServerUrl,
  type ExecFileLike,
} from "./daemon-service";

const report = (over: Record<string, unknown> = {}) =>
  JSON.stringify({
    paired: true,
    server: "https://ton618.ai-skills.sh",
    nodeId: "device-1",
    configPath: "/x/daemon.json",
    service: "launchd",
    serviceStatus: { installed: true, enabled: true, running: true, pid: 9 },
    daemon: { pid: 9, runsAs: "desktop", connected: true },
    ...over,
  });

function fakeExec(responses: Array<{ code: number; stdout?: string; stderr?: string }>) {
  const calls: Array<{ file: string; args: string[]; env: NodeJS.ProcessEnv }> = [];
  const exec: ExecFileLike = async (file, args, options) => {
    calls.push({ file, args, env: options.env });
    const r = responses.shift() ?? { code: 0 };
    return { code: r.code, stdout: r.stdout ?? "", stderr: r.stderr ?? "" };
  };
  return { exec, calls };
}

describe("daemon service (TON-143)", () => {
  it("compares servers across http/ws schemes and the /ws/nodes suffix", () => {
    assert.equal(sameServerUrl("https://Ton618.ai-skills.sh", "wss://ton618.ai-skills.sh/ws/nodes"), true);
    assert.equal(sameServerUrl("http://127.0.0.1:8618", "ws://127.0.0.1:8618/ws/nodes"), true);
    assert.equal(sameServerUrl("https://a.example", "https://b.example"), false);
    assert.equal(sameServerUrl("http://h:1", "https://h:1"), false);
    assert.equal(sameServerUrl(undefined, "https://a"), false);
    assert.equal(httpServerUrl("wss://ton618.ai-skills.sh/ws/nodes"), "https://ton618.ai-skills.sh");
    assert.equal(httpServerUrl("ws://127.0.0.1:8618/ws/nodes/"), "http://127.0.0.1:8618");
  });

  it("parses status --json and ignores junk", () => {
    assert.equal(parseReport(report())?.nodeId, "device-1");
    assert.equal(parseReport("noise\n" + report())?.daemon?.connected, true);
    assert.equal(parseReport("not json"), null);
    assert.equal(parseReport('{"other":1}'), null);
  });

  it("passes the node token in the environment, never on the command line", async () => {
    const { exec, calls } = fakeExec([{ code: 0, stdout: report() }]);
    const svc = new DaemonServiceController({
      findBinary: () => "/Users/me/.ton618/bin/ton618-daemon",
      exec,
      env: { PATH: "/usr/bin", TON618_NODE_TOKEN: "leak" },
      label: "ai.ton618.daemon.test",
    });
    const res = await svc.install({
      serverUrl: "https://ton618.ai-skills.sh",
      nodeId: "device-1",
      nodeToken: "ton_nt_secret",
      name: "Mac",
    });
    assert.equal(res.ok, true);
    assert.equal(res.report?.nodeId, "device-1");
    const call = calls[0]!;
    assert.equal(call.file, "/Users/me/.ton618/bin/ton618-daemon");
    assert.equal(call.args[0], "install");
    assert.equal(call.args.includes("ton_nt_secret"), false);
    assert.equal(call.env.TON618_NODE_TOKEN, "ton_nt_secret");
    assert.equal(call.env.TON618_SERVICE_LABEL, "ai.ton618.daemon.test");
    assert.deepEqual(call.args.slice(call.args.indexOf("--managed-by"), call.args.indexOf("--managed-by") + 2), [
      "--managed-by",
      "desktop",
    ]);

    // Other calls never carry a token, even one inherited from the app's environment.
    const { exec: exec2, calls: calls2 } = fakeExec([{ code: 0, stdout: report() }]);
    const svc2 = new DaemonServiceController({ findBinary: () => "/b", exec: exec2, env: { TON618_NODE_TOKEN: "leak" } });
    await svc2.status();
    assert.equal(calls2[0]!.env.TON618_NODE_TOKEN, undefined);
    assert.equal(calls2[0]!.env.TON618_SERVICE_LABEL, "ai.ton618.daemon");
  });

  it("reports a pairing with another server instead of replacing it", async () => {
    const { exec } = fakeExec([
      { code: EXIT_PAIRED_ELSEWHERE, stderr: "ton618-daemon: this computer is already paired with https://other as device-9\n" },
    ]);
    const svc = new DaemonServiceController({ findBinary: () => "/b", exec });
    const res = await svc.install({ serverUrl: "https://ton618.ai-skills.sh", nodeId: "d", nodeToken: "t", name: "n" });
    assert.equal(res.ok, false);
    assert.equal(res.pairedElsewhere, true);
    assert.match(res.error ?? "", /already paired with https:\/\/other/);
  });

  it("without a binary nothing runs", async () => {
    const { exec, calls } = fakeExec([]);
    const svc = new DaemonServiceController({ findBinary: () => null, exec });
    assert.equal(await svc.status(), null);
    assert.equal(await svc.start(), false);
    assert.equal(calls.length, 0);
  });

  it("scopes status/start/stop/uninstall to a specific server with --server", async () => {
    const { exec, calls } = fakeExec([
      { code: 0, stdout: report({ server: "https://beta.example" }) },
      { code: 0 },
      { code: 0 },
      { code: 0 },
    ]);
    const svc = new DaemonServiceController({ findBinary: () => "/b", exec });
    await svc.status("wss://beta.example/ws/nodes");
    await svc.start("wss://beta.example/ws/nodes");
    await svc.stop("https://beta.example/");
    await svc.uninstall("https://beta.example");
    assert.deepEqual(calls.map((c) => c.args), [
      ["status", "--json", "--server", "https://beta.example"],
      ["start", "--wait", "0", "--server", "https://beta.example"],
      ["stop", "--server", "https://beta.example"],
      ["uninstall", "--server", "https://beta.example"],
    ]);
  });
});
