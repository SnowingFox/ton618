import { describe, expect, test } from "bun:test";
import type { CloudConfig } from "@ton618/core";
import {
  buildShellTerminalTheme,
  canOpenCloudShell,
  classifyShellKeyEvent,
  deriveShellTabLabel,
  deriveShellTabTooltip,
  parseShellServerFrame,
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
