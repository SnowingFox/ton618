import { describe, expect, it } from "vitest";
import { ApiError } from "../src/http";
import {
  MAX_EXEC_TIMEOUT_MS,
  MAX_KEEPALIVE_MS,
  parseEntrypointVar,
  parseEnv,
  parseExec,
  parseGenerationParam,
  parseInstance,
  parseKeepAlive,
  parseLabels,
  parseStart,
  parseStop,
  parseUntil,
  validateMachineId,
  withIdentityLabels,
} from "../src/validate";

function code(fn: () => unknown): string | undefined {
  try {
    fn();
  } catch (err) {
    if (err instanceof ApiError) return `${err.status}:${err.code}`;
    throw err;
  }
  return undefined;
}

const NOW = Date.parse("2026-12-11T00:00:00Z");

describe("parseStart", () => {
  it("requires a positive integer generation", () => {
    expect(code(() => parseStart({}, NOW))).toBe("400:invalid_request");
    expect(code(() => parseStart({ generation: 0 }, NOW))).toBe("400:invalid_request");
    expect(code(() => parseStart({ generation: 1.5 }, NOW))).toBe("400:invalid_request");
    expect(parseStart({ generation: 3 }, NOW)).toEqual({ generation: 3, resume: false });
  });

  it("rejects image together with snapshotId", () => {
    expect(code(() => parseStart({ generation: 1, image: "machine", snapshotId: "s1" }, NOW))).toBe("400:invalid_request");
  });

  it("parses every optional field", () => {
    const r = parseStart(
      {
        generation: 2,
        snapshotId: "a1b2-c3",
        instance: { vcpu: 2, memoryMib: 8192, diskMb: 20000 },
        env: { TON618_NODE_ID: "machine-m1" },
        labels: { "ton618.machine": "m1", "ton618.ws": "w1" },
        entrypoint: ["sleep", "infinity"],
        enableInternet: false,
        keepAliveUntil: "2026-12-11T00:30:00Z",
      },
      NOW,
    );
    expect(r).toEqual({
      generation: 2,
      resume: false,
      snapshotId: "a1b2-c3",
      instance: { vcpu: 2, memoryMib: 8192, diskMb: 20000 },
      env: { TON618_NODE_ID: "machine-m1" },
      labels: { "ton618.ws": "w1" },
      entrypoint: ["sleep", "infinity"],
      enableInternet: false,
      keepAliveUntil: NOW + 30 * 60_000,
    });
  });

  it("treats an empty snapshotId as absent", () => {
    expect(parseStart({ generation: 1, snapshotId: "" }, NOW).snapshotId).toBeUndefined();
  });
});

describe("parseInstance", () => {
  it("accepts named types and rejects legacy aliases", () => {
    expect(parseInstance("standard-4")).toBe("standard-4");
    expect(code(() => parseInstance("dev"))).toBe("400:invalid_instance");
    expect(code(() => parseInstance("standard"))).toBe("400:invalid_instance");
  });

  it("enforces durable_object custom minimums", () => {
    expect(parseInstance({ vcpu: 0.0625, memoryMib: 256, diskMb: 2000 })).toEqual({ vcpu: 0.0625, memoryMib: 256, diskMb: 2000 });
    expect(code(() => parseInstance({ vcpu: 0.01, memoryMib: 256, diskMb: 2000 }))).toBe("400:invalid_instance");
    expect(code(() => parseInstance({ vcpu: 1, memoryMib: 128, diskMb: 2000 }))).toBe("400:invalid_instance");
    expect(code(() => parseInstance({ vcpu: 1, memoryMib: 4096, diskMb: 1000 }))).toBe("400:invalid_instance");
    expect(code(() => parseInstance({ vcpu: 1, memoryMib: 4096.5, diskMb: 2000 }))).toBe("400:invalid_instance");
    expect(code(() => parseInstance([1, 2, 3]))).toBe("400:invalid_instance");
  });
});

describe("parseEnv", () => {
  it("rejects names with '=' or NUL and non-string values", () => {
    expect(code(() => parseEnv({ "A=B": "x" }))).toBe("400:invalid_env");
    expect(code(() => parseEnv({ A: "x\0y" }))).toBe("400:invalid_env");
    expect(code(() => parseEnv({ A: 1 }))).toBe("400:invalid_request");
  });

  it("enforces the per-variable and total byte limits", () => {
    expect(code(() => parseEnv({ BIG: "x".repeat(16_000) }))).toBe("400:invalid_env");
    expect(parseEnv({ OK: "x".repeat(15_998) })).toHaveProperty("OK");
    const many: Record<string, string> = {};
    for (let i = 0; i < 41; i++) many[`V${i}`] = "x".repeat(15_990);
    expect(code(() => parseEnv(many))).toBe("400:invalid_env");
  });
});

describe("parseLabels / withIdentityLabels", () => {
  it("enforces count and byte limits", () => {
    const nine: Record<string, string> = {};
    for (let i = 0; i < 9; i++) nine[`l${i}`] = "v";
    expect(code(() => parseLabels(nine))).toBe("400:invalid_labels");
    // Identity labels from the caller are dropped, not counted.
    const eight: Record<string, string> = { "ton618.gen": "9" };
    for (let i = 0; i < 8; i++) eight[`l${i}`] = "v";
    expect(Object.keys(parseLabels(eight))).toHaveLength(8);
    expect(code(() => parseLabels({ "a-very-long-label-name": "v" }))).toBe("400:invalid_labels");
    expect(code(() => parseLabels({ k: "v".repeat(65) }))).toBe("400:invalid_labels");
    expect(code(() => parseLabels({ k: "bad\nvalue" }))).toBe("400:invalid_labels");
    expect(parseLabels({ "ton618.machine": "m1", k: "v" })).toEqual({ k: "v" });
  });

  it("always sets the identity labels of the generation", () => {
    expect(withIdentityLabels({}, "m1", 4)).toEqual({ "ton618.machine": "m1", "ton618.gen": "4" });
    expect(withIdentityLabels({ "ton618.machine": "x", "ton618.gen": "1", k: "v" }, "m1", 4)).toEqual({ k: "v", "ton618.machine": "m1", "ton618.gen": "4" });
    const eight: Record<string, string> = {};
    for (let i = 0; i < 8; i++) eight[`l${i}`] = "v";
    expect(Object.keys(withIdentityLabels(eight, "m1", 1))).toHaveLength(10);
    expect(new TextEncoder().encode(withIdentityLabels({}, "é".repeat(40), 1)["ton618.machine"]).byteLength).toBeLessThanOrEqual(64);
  });
});

describe("parseUntil / parseKeepAlive", () => {
  it("accepts RFC 3339 and epoch ms, clamped to [now, now+24h]", () => {
    expect(parseUntil("2026-12-11T01:00:00Z", NOW, "until")).toBe(NOW + 3_600_000);
    expect(parseUntil(NOW + 5, NOW, "until")).toBe(NOW + 5);
    expect(parseUntil("2020-01-01T00:00:00Z", NOW, "until")).toBe(NOW);
    expect(parseUntil(NOW + 10 * MAX_KEEPALIVE_MS, NOW, "until")).toBe(NOW + MAX_KEEPALIVE_MS);
    expect(code(() => parseUntil("tomorrow", NOW, "until"))).toBe("400:invalid_request");
    expect(code(() => parseUntil(true, NOW, "until"))).toBe("400:invalid_request");
  });

  it("requires until", () => {
    expect(code(() => parseKeepAlive({}, NOW))).toBe("400:invalid_request");
    expect(parseKeepAlive({ until: NOW + 1000, generation: 2 }, NOW)).toEqual({ until: NOW + 1000, generation: 2 });
  });
});

describe("parseStop", () => {
  it("parses and caps reuseSnapshotWithinMs", () => {
    expect(parseStop({})).toEqual({ snapshot: false });
    expect(parseStop({ snapshot: true, reuseSnapshotWithinMs: 60_000, generation: 2 })).toEqual({ snapshot: true, reuseSnapshotWithinMs: 60_000, generation: 2 });
    expect(parseStop({ reuseSnapshotWithinMs: 0 })).toEqual({ snapshot: false });
    expect(parseStop({ reuseSnapshotWithinMs: 10 ** 9 }).reuseSnapshotWithinMs).toBe(600_000);
    expect(code(() => parseStop({ reuseSnapshotWithinMs: -1 }))).toBe("400:invalid_request");
    expect(code(() => parseStop({ snapshot: "yes" }))).toBe("400:invalid_request");
  });
});

describe("parseExec", () => {
  it("requires argv and caps the timeout", () => {
    expect(code(() => parseExec({}))).toBe("400:invalid_request");
    expect(code(() => parseExec({ argv: [] }))).toBe("400:invalid_request");
    expect(code(() => parseExec({ argv: ["uname", 1] }))).toBe("400:invalid_request");
    expect(code(() => parseExec({ argv: ["uname"], timeoutMs: -1 }))).toBe("400:invalid_request");
    expect(parseExec({ argv: ["uname", "-a"] })).toEqual({ argv: ["uname", "-a"], timeoutMs: 30_000 });
    expect(parseExec({ argv: ["sleep", "1"], timeoutMs: 10 ** 9 }).timeoutMs).toBe(MAX_EXEC_TIMEOUT_MS);
  });
});

describe("ids and vars", () => {
  it("validates machine ids", () => {
    expect(validateMachineId("0b6f8c1e-3d6a-4e2b-9c55-0d6c0e8f2a11")).toBeTruthy();
    expect(code(() => validateMachineId(""))).toBe("400:invalid_machine_id");
    expect(code(() => validateMachineId("../etc"))).toBe("400:invalid_machine_id");
    expect(code(() => validateMachineId("a b"))).toBe("400:invalid_machine_id");
  });

  it("parses the generation query parameter", () => {
    expect(parseGenerationParam(null)).toBeUndefined();
    expect(parseGenerationParam("")).toBeUndefined();
    expect(parseGenerationParam("7")).toBe(7);
    expect(code(() => parseGenerationParam("x"))).toBe("400:invalid_request");
  });

  it("parses DEFAULT_ENTRYPOINT", () => {
    expect(parseEntrypointVar(undefined, ["a"])).toEqual(["a"]);
    expect(parseEntrypointVar('["sleep","infinity"]', ["a"])).toEqual(["sleep", "infinity"]);
    expect(code(() => parseEntrypointVar("sleep", ["a"]))).toBe("500:not_configured");
    expect(code(() => parseEntrypointVar("[]", ["a"]))).toBe("500:not_configured");
  });
});
