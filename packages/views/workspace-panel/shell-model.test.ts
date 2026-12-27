import { describe, expect, test } from "bun:test";
import type { CloudConfig } from "@ton618/core";
import { isDesktopMenuAvailable } from "./desktop-tab-model";
import {
  SHELL_INPUT_CHUNK_BYTES,
  SHELL_TERMINAL_FONT_FAMILY,
  SHELL_TERMINAL_FONT_SIZE,
  SHELL_TERMINAL_LINE_HEIGHT,
  SHELL_WS_CLOSE_DETACH,
  buildShellTerminalTheme,
  canOpenCloudShell,
  canOpenDeviceShell,
  chunkShellInputBytes,
  classifyShellKeyEvent,
  closeShellSocket,
  deriveShellTabLabel,
  deriveShellTabTooltip,
  encodeShellInputChunks,
  fitShellTerminal,
  isValidBrowserWsCloseCode,
  parseShellServerFrame,
  resolveShellSandboxRecovery,
  shouldOfferShellWake,
} from "./shell-model";

const makeConfig = (over: Partial<CloudConfig> = {}): CloudConfig => ({
  enabled: true,
  provider: {
    id: "e2b",
    label: "E2B",
    available: true,
    isolation: "microvm",
    pause: true,
    memoryPause: true,
    snapshots: true,
    memorySnapshot: false,
    metrics: true,
    logs: true,
    pty: true,
  },
  sizes: [],
  defaultSize: "large",
  limits: {
    maxRunning: 5,
    idleAction: "kill",
    idleAfterSeconds: 300,
    pausedRetentionSeconds: 604_800,
    maxRunSeconds: 86_400,
    snapshotExpireAfterSeconds: 604_800,
  },
  running: 0,
  ratePerHourMicros: 0,
  ...over,
});

describe("canOpenCloudShell (TON-224 capability gate)", () => {
  test("enabled only for cloud threads when Cloud is on and provider advertises pty", () => {
    expect(canOpenCloudShell({ isCloud: true, cloudConfig: makeConfig() })).toBe(true);
    expect(canOpenCloudShell({ isCloud: false, cloudConfig: makeConfig() })).toBe(false);
    expect(canOpenCloudShell({ isCloud: true, cloudConfig: makeConfig({ enabled: false }) })).toBe(false);
    expect(
      canOpenCloudShell({
        isCloud: true,
        cloudConfig: makeConfig({
          provider: { ...makeConfig().provider!, pty: false },
        }),
      }),
    ).toBe(false);
    expect(
      canOpenCloudShell({
        isCloud: true,
        cloudConfig: makeConfig({
          provider: { ...makeConfig().provider!, pty: undefined },
        }),
      }),
    ).toBe(false);
    expect(canOpenCloudShell({ isCloud: true, cloudConfig: undefined })).toBe(false);
  });

  test("prefers live sandbox provider capabilities on failover and falls back to primary before allocation (Finding #37)", () => {
    const primaryWithPTY = makeConfig();
    const primaryWithoutPTY = makeConfig({
      provider: { ...makeConfig().provider!, pty: false },
    });
    const providerNoPTY = { ...makeConfig().provider!, id: "fallback", pty: false };
    const providerWithPTY = { ...makeConfig().provider!, id: "fallback", pty: true };

    // Live sandbox failed over to a service WITHOUT PTY -> hide Shell even though primary has PTY.
    expect(
      canOpenCloudShell({
        isCloud: true,
        cloudConfig: primaryWithPTY,
        sandboxProvider: providerNoPTY,
        liveSandbox: { state: "running" },
      }),
    ).toBe(false);

    // Live sandbox running on a service WITH PTY -> show Shell even if primary lacks PTY.
    expect(
      canOpenCloudShell({
        isCloud: true,
        cloudConfig: primaryWithoutPTY,
        sandboxProvider: providerWithPTY,
        liveSandbox: { state: "running" },
      }),
    ).toBe(true);

    // Before allocation (liveSandbox: null) or after termination -> fall back to primary provider.
    expect(
      canOpenCloudShell({
        isCloud: true,
        cloudConfig: primaryWithPTY,
        sandboxProvider: providerNoPTY,
        liveSandbox: null,
      }),
    ).toBe(true);
    expect(
      canOpenCloudShell({
        isCloud: true,
        cloudConfig: primaryWithPTY,
        sandboxProvider: providerNoPTY,
        liveSandbox: { state: "killed" },
      }),
    ).toBe(true);
  });
});

describe("canOpenDeviceShell (TON-246 device PTY capability gate)", () => {
  const localTarget = { id: "tgt-dev-1", kind: "local" as const, nodeId: "dev-1" };
  const onlinePtyNode = {
    id: "dev-1",
    status: "online" as const,
    capabilities: ["local", "ssh", "docker", "magpie", "worktrees", "pty"],
  };

  test("enabled for editable local/device threads when node is online and advertises pty", () => {
    expect(
      canOpenDeviceShell({
        isCloud: false,
        canEdit: true,
        target: localTarget,
        nodes: [onlinePtyNode],
      }),
    ).toBe(true);
    // Desktop remains strictly Cloud-only even when device Shell is available (TON-246).
    expect(
      isDesktopMenuAvailable({
        isCloud: false,
        cloudConfig: makeConfig(),
        canEdit: true,
      }),
    ).toBe(false);
  });

  test("hidden for cloud threads, read-only viewers, offline devices, legacy daemons, non-local targets, and hidden personal devices", () => {
    expect(
      canOpenDeviceShell({ isCloud: true, canEdit: true, target: localTarget, nodes: [onlinePtyNode] }),
    ).toBe(false);
    expect(
      canOpenDeviceShell({ isCloud: false, canEdit: false, target: localTarget, nodes: [onlinePtyNode] }),
    ).toBe(false);
    expect(
      canOpenDeviceShell({
        isCloud: false,
        canEdit: true,
        target: localTarget,
        nodes: [{ ...onlinePtyNode, status: "offline" }],
      }),
    ).toBe(false);
    expect(
      canOpenDeviceShell({
        isCloud: false,
        canEdit: true,
        target: localTarget,
        nodes: [{ ...onlinePtyNode, capabilities: ["local", "ssh", "docker", "magpie", "worktrees"] }],
      }),
    ).toBe(false);
    expect(
      canOpenDeviceShell({
        isCloud: false,
        canEdit: true,
        target: { id: "tgt-ssh-1", kind: "ssh", nodeId: "ssh-1" },
        nodes: [{ id: "ssh-1", status: "online", capabilities: ["ssh"] }],
      }),
    ).toBe(false);
    expect(
      canOpenDeviceShell({
        isCloud: false,
        canEdit: true,
        target: { id: "tgt-docker-1", kind: "docker", nodeId: "dev-1" },
        nodes: [onlinePtyNode],
      }),
    ).toBe(false);
    expect(
      canOpenDeviceShell({
        isCloud: false,
        canEdit: true,
        target: { ...localTarget, machineId: "mach-1" },
        nodes: [onlinePtyNode],
      }),
    ).toBe(false);
    // Another member's personal device is omitted from the caller's visible targets/nodes.
    expect(
      canOpenDeviceShell({ isCloud: false, canEdit: true, target: null, nodes: [onlinePtyNode] }),
    ).toBe(false);
    expect(
      canOpenDeviceShell({ isCloud: false, canEdit: true, target: localTarget, nodes: [] }),
    ).toBe(false);
  });
});

describe("closeShellSocket & close code validation (Finding #25)", () => {
  test("validates WHATWG browser-permitted close codes and rejects 1001", () => {
    expect(isValidBrowserWsCloseCode(SHELL_WS_CLOSE_DETACH)).toBe(true);
    expect(SHELL_WS_CLOSE_DETACH).toBe(1000);
    expect(isValidBrowserWsCloseCode(1000)).toBe(true);
    expect(isValidBrowserWsCloseCode(3000)).toBe(true);
    expect(isValidBrowserWsCloseCode(4403)).toBe(true);
    expect(isValidBrowserWsCloseCode(4999)).toBe(true);
    expect(isValidBrowserWsCloseCode(1001)).toBe(false);
    expect(isValidBrowserWsCloseCode(1006)).toBe(false);
    expect(isValidBrowserWsCloseCode(2999)).toBe(false);
    expect(isValidBrowserWsCloseCode(5000)).toBe(false);
  });

  test("closes OPEN/CONNECTING sockets with browser-valid code 1000 (clamping 1001)", () => {
    const calls: Array<{ code?: number; reason?: string }> = [];
    const makeSock = (readyState: number) => ({
      readyState,
      close: (code?: number, reason?: string) => {
        calls.push({ code, reason });
      },
    });

    closeShellSocket(makeSock(1), SHELL_WS_CLOSE_DETACH, "detached");
    closeShellSocket(makeSock(0), 1001, "forbidden");
    closeShellSocket(makeSock(2), 1000, "already-closing");
    closeShellSocket(makeSock(3), 1000, "already-closed");

    expect(calls).toEqual([
      { code: 1000, reason: "detached" },
      { code: 1000, reason: "forbidden" },
    ]);
  });
});

describe("resolveShellSandboxRecovery (Finding #28)", () => {
  test("detects evicted/ended/sleeping sandboxes and rebinds replaced sandboxes instead of looping on dead ids", () => {
    // Evicted / missing sandbox -> wake needed (clears stale pid, surfaces Wake machine).
    expect(resolveShellSandboxRecovery("sbx_dead", null)).toEqual({
      action: "wake_needed",
      errorCode: "sandbox_ended",
      message: "Machine ended",
    });
    expect(resolveShellSandboxRecovery("sbx_dead", { id: "sbx_dead", state: "killed" })).toEqual({
      action: "wake_needed",
      errorCode: "sandbox_ended",
      message: "Machine ended",
    });
    expect(resolveShellSandboxRecovery("sbx_dead", { id: "sbx_dead", state: "failed" })).toEqual({
      action: "wake_needed",
      errorCode: "sandbox_ended",
      message: "Machine ended",
    });
    expect(resolveShellSandboxRecovery("sbx_dead", { id: "sbx_dead", state: "paused" })).toEqual({
      action: "wake_needed",
      errorCode: "sandbox_sleeping",
      message: "Machine is sleeping",
    });

    // Thread moved to a new live sandbox -> rebind tab cleanly in place.
    expect(resolveShellSandboxRecovery("sbx_old", { id: "sbx_new", state: "running" })).toEqual({
      action: "rebind",
      sandboxId: "sbx_new",
    });

    // Same sandbox still running -> normal reconnect retry.
    expect(resolveShellSandboxRecovery("sbx_live", { id: "sbx_live", state: "running" })).toEqual({
      action: "retry_same",
    });

    expect(shouldOfferShellWake("sandbox_ended")).toBe(true);
    expect(shouldOfferShellWake("sandbox_sleeping")).toBe(true);
    expect(shouldOfferShellWake("connection_closed")).toBe(true);
    expect(shouldOfferShellWake("wake_failed")).toBe(true);
    expect(shouldOfferShellWake("access_revoked")).toBe(false);
    expect(shouldOfferShellWake(null)).toBe(false);
  });
});

describe("chunkShellInputBytes & encodeShellInputChunks (Finding #47)", () => {
  test("chunks large UTF-8 pastes into <= 32 KiB frames without dropping or corrupting bytes", () => {
    expect(encodeShellInputChunks("")).toEqual([]);
    expect(chunkShellInputBytes(new Uint8Array(0))).toEqual([]);

    // ~300 KiB multi-byte UTF-8 paste (larger than server's 256 KiB WS read limit).
    const payload = "hello-🚀-世界\n".repeat(20_000);
    const totalBytes = new TextEncoder().encode(payload).byteLength;
    expect(totalBytes).toBeGreaterThan(256 * 1024);

    const chunks = encodeShellInputChunks(payload);
    expect(chunks.length).toBeGreaterThan(1);
    for (const c of chunks) {
      expect(c.byteLength).toBeGreaterThan(0);
      expect(c.byteLength).toBeLessThanOrEqual(SHELL_INPUT_CHUNK_BYTES);
    }

    // Reassemble all frames and verify exact byte-for-byte UTF-8 round-trip.
    const merged = new Uint8Array(chunks.reduce((acc, c) => acc + c.byteLength, 0));
    let off = 0;
    for (const c of chunks) {
      merged.set(c, off);
      off += c.byteLength;
    }
    expect(new TextDecoder().decode(merged)).toBe(payload);
  });
});

describe("buildShellTerminalTheme", () => {
  test("matches light and dark panel surfaces cleanly", () => {
    const light = buildShellTerminalTheme(false);
    const dark = buildShellTerminalTheme(true);
    expect(light.background).toBe("#fbfbfc");
    expect(dark.background).toBe("#111212");
    expect(light.foreground).not.toBe(dark.foreground);
  });
});

describe("deriveShellTabLabel and deriveShellTabTooltip (UI-REVIEW A1)", () => {
  test("tabs stay titled Shell, Shell 2; cwd appears only in tooltip", () => {
    expect(deriveShellTabLabel(1)).toBe("Shell");
    expect(deriveShellTabLabel(2)).toBe("Shell 2");
    expect(deriveShellTabLabel(3)).toBe("Shell 3");

    expect(deriveShellTabTooltip(null, "/workspace", false, 1)).toBe("Shell");
    expect(deriveShellTabTooltip(null, "/workspace", false, 2)).toBe("Shell 2");
    expect(deriveShellTabTooltip(null, "/workspace", true, 1)).toBe("Shell · /workspace");
    expect(deriveShellTabTooltip(null, "/workspace", true, 2)).toBe("Shell 2 · /workspace");
    expect(deriveShellTabTooltip("user@cloud: /workspace/packages/views", "/workspace", true, 1)).toBe(
      "Shell · /workspace/packages/views",
    );
    expect(deriveShellTabTooltip("user@cloud: ~", "/workspace", true, 1)).toBe("Shell · ~");
    expect(deriveShellTabTooltip("vim server.go", "/workspace", true, 2)).toBe("Shell 2 · vim server.go");
  });
});

describe("classifyShellKeyEvent", () => {
  test("copies on Cmd+C / Ctrl+Shift+C only with selection, passes Ctrl+C through as SIGINT", () => {
    expect(
      classifyShellKeyEvent({ key: "c", metaKey: true, ctrlKey: false, shiftKey: false }, true),
    ).toBe("copy");
    expect(
      classifyShellKeyEvent({ key: "c", metaKey: true, ctrlKey: false, shiftKey: false }, false),
    ).toBe("pass");
    expect(
      classifyShellKeyEvent({ key: "c", metaKey: false, ctrlKey: true, shiftKey: false }, true),
    ).toBe("pass");
    expect(
      classifyShellKeyEvent({ key: "C", metaKey: false, ctrlKey: true, shiftKey: true }, true),
    ).toBe("copy");
    expect(
      classifyShellKeyEvent({ key: "V", metaKey: false, ctrlKey: true, shiftKey: true }, false),
    ).toBe("paste");
    expect(
      classifyShellKeyEvent({ key: "v", metaKey: true, ctrlKey: false, shiftKey: false }, false),
    ).toBe("pass");
  });
});

describe("parseShellServerFrame", () => {
  test("a new shell can come with a line for the person", () => {
    const frame = parseShellServerFrame('{"type":"ready","pid":7,"message":"The earlier shell has ended."}');
    expect(frame?.type === "ready" && frame.message).toBe("The earlier shell has ended.");
  });

  test("parses valid server control frames and ignores malformed JSON", () => {
    expect(parseShellServerFrame('{"type":"status","stage":"waking","message":"Waking machine"}')).toEqual({
      type: "status",
      stage: "waking",
      message: "Waking machine",
    });
    expect(
      parseShellServerFrame('{"type":"ready","pid":42,"cwd":"/workspace","readOnly":true,"reattached":true}'),
    ).toEqual({
      type: "ready",
      pid: 42,
      cols: undefined,
      rows: undefined,
      cwd: "/workspace",
      readOnly: true,
      reattached: true,
      replays: false,
      keepsShell: false,
    });
    expect(parseShellServerFrame('{"type":"exit","exitCode":130,"status":"SIGINT"}')).toEqual({
      type: "exit",
      exitCode: 130,
      status: "SIGINT",
      message: undefined,
    });
    expect(parseShellServerFrame('{"type":"error","code":"read_only","message":"Read-only"}')).toEqual({
      type: "error",
      code: "read_only",
      message: "Read-only",
    });
    expect(parseShellServerFrame('{"type":"pong"}')).toEqual({ type: "pong" });
    expect(parseShellServerFrame("not json")).toBeNull();
    expect(parseShellServerFrame('{"type":"unknown"}')).toBeNull();
  });
});

describe("shell typography & fitShellTerminal (TON-250)", () => {
  test("uses crisp 12px JetBrainsMono Nerd Font typography", () => {
    expect(SHELL_TERMINAL_FONT_SIZE).toBe(12);
    expect(SHELL_TERMINAL_LINE_HEIGHT).toBeGreaterThanOrEqual(1.0);
    expect(SHELL_TERMINAL_LINE_HEIGHT).toBeLessThanOrEqual(1.15);
    expect(SHELL_TERMINAL_FONT_FAMILY).toContain("JetBrainsMono Nerd Font Mono");
  });

  test("skips hidden/zero-size containers and re-measures character cells on font load", () => {
    let fits = 0;
    let measures = 0;
    let clears = 0;
    const term = {
      cols: 100,
      rows: 32,
      clearTextureAtlas: () => {
        clears += 1;
      },
      _core: {
        _charSizeService: {
          measure: () => {
            measures += 1;
          },
        },
      },
    };
    const fitAddon = {
      fit: () => {
        fits += 1;
      },
    };

    expect(fitShellTerminal(term, fitAddon, { clientWidth: 0, clientHeight: 500 })).toBeNull();
    expect(fitShellTerminal(term, fitAddon, { clientWidth: 600, clientHeight: 0 })).toBeNull();
    expect(fits).toBe(0);

    expect(fitShellTerminal(term, fitAddon, { clientWidth: 600, clientHeight: 500 })).toEqual({
      cols: 100,
      rows: 32,
    });
    expect(fits).toBe(1);
    expect(measures).toBe(0);
    expect(clears).toBe(0);

    expect(
      fitShellTerminal(term, fitAddon, { clientWidth: 600, clientHeight: 500 }, { reMeasure: true }),
    ).toEqual({ cols: 100, rows: 32 });
    expect(fits).toBe(2);
    expect(measures).toBe(1);
    expect(clears).toBe(1);
  });
});
