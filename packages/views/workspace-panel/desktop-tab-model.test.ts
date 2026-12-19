import { describe, expect, test } from "bun:test";
import { buildCloudSandboxWsUrl, type CloudConfig, type CloudProviderInfo } from "@ton618/core";
import {
  clampDesktopGeometry,
  classifyDesktopError,
  desktopReconnectDelayMs,
  desktopStatusMeta,
  handleInboundRemoteClipboard,
  isDesktopMenuAvailable,
  shouldResizeDesktop,
} from "./desktop-tab-model";

const DESKTOP_PROVIDER: CloudProviderInfo = {
  id: "e2b",
  label: "E2B",
  available: true,
  isolation: "container",
  pause: true,
  memoryPause: false,
  snapshots: true,
  memorySnapshot: false,
  metrics: true,
  logs: true,
  pty: true,
  desktop: true,
  ports: true,
  desktopPort: 6080,
};

const CLOUD_CONFIG: CloudConfig = {
  enabled: true,
  provider: DESKTOP_PROVIDER,
  sizes: [],
  defaultSize: "large",
  limits: {
    maxRunning: 5,
    idleAction: "kill",
    idleAfterSeconds: 300,
    pausedRetentionSeconds: 604800,
    maxRunSeconds: 86400,
    snapshotExpireAfterSeconds: 604800,
  },
  running: 1,
  ratePerHourMicros: 0,
};

describe("desktopStatusMeta", () => {
  test("reports shared Waking machine -> Connecting to desktop -> Live / View only states", () => {
    expect(desktopStatusMeta("live", false)).toEqual({
      label: "Live",
      loader: false,
      dotClass: "bg-success/80",
    });
    expect(desktopStatusMeta("live", true)).toEqual({
      label: "View only",
      loader: false,
      dotClass: "bg-muted-foreground-2",
    });
    expect(desktopStatusMeta("waking", false)).toEqual({
      label: "Waking machine",
      loader: true,
      dotClass: "bg-muted-foreground-2",
    });
    expect(desktopStatusMeta("starting", false).label).toBe("Connecting to desktop");
    expect(desktopStatusMeta("connecting", false).label).toBe("Connecting to desktop");
    expect(desktopStatusMeta("connecting", false).loader).toBe(true);
    expect(desktopStatusMeta("reconnecting", false).loader).toBe(true);
    expect(desktopStatusMeta("disconnected", false).label).toBe("Disconnected");
  });
});

describe("isDesktopMenuAvailable", () => {
  test("requires cloud thread + desktop & ports capabilities", () => {
    expect(
      isDesktopMenuAvailable({ isCloud: false, cloudConfig: CLOUD_CONFIG, canEdit: true }),
    ).toBe(false);
    expect(
      isDesktopMenuAvailable({ isCloud: true, cloudConfig: CLOUD_CONFIG, canEdit: true }),
    ).toBe(true);
    expect(
      isDesktopMenuAvailable({
        isCloud: true,
        cloudConfig: { ...CLOUD_CONFIG, provider: { ...DESKTOP_PROVIDER, desktop: false } },
        canEdit: true,
      }),
    ).toBe(false);
    expect(
      isDesktopMenuAvailable({
        isCloud: true,
        cloudConfig: { ...CLOUD_CONFIG, provider: { ...DESKTOP_PROVIDER, ports: false } },
        canEdit: true,
      }),
    ).toBe(false);
  });

  test("prefers sandbox-specific provider capability over workspace primary provider", () => {
    expect(
      isDesktopMenuAvailable({
        isCloud: true,
        cloudConfig: CLOUD_CONFIG,
        sandboxProvider: { ...DESKTOP_PROVIDER, desktop: false },
        canEdit: true,
      }),
    ).toBe(false);
  });

  test("hides Desktop for read-only viewers unless the machine is already running", () => {
    expect(
      isDesktopMenuAvailable({
        isCloud: true,
        cloudConfig: CLOUD_CONFIG,
        liveSandbox: null,
        canEdit: false,
      }),
    ).toBe(false);
    expect(
      isDesktopMenuAvailable({
        isCloud: true,
        cloudConfig: CLOUD_CONFIG,
        liveSandbox: { state: "paused" },
        canEdit: false,
      }),
    ).toBe(false);
    expect(
      isDesktopMenuAvailable({
        isCloud: true,
        cloudConfig: CLOUD_CONFIG,
        liveSandbox: { state: "running" },
        canEdit: false,
      }),
    ).toBe(true);
  });
});

describe("classifyDesktopError", () => {
  test("maps server error codes to restrained machine wording", () => {
    expect(classifyDesktopError({ status: 501, code: "desktop_unsupported" })).toMatchObject({
      title: "Desktop is not available on this provider",
      canRetry: false,
    });
    expect(classifyDesktopError({ status: 403, code: "desktop_not_running" })).toMatchObject({
      title: "Desktop isn't running yet",
      canRetry: true,
    });
    expect(classifyDesktopError({ status: 402, code: "out_of_credits" }).canRetry).toBe(false);
    expect(classifyDesktopError({ status: 409, code: "sandbox_not_running" })).toMatchObject({
      title: "Machine isn't running",
      canRetry: true,
    });
    expect(classifyDesktopError(new Error("network failed"))).toMatchObject({
      title: "Couldn't connect to desktop",
      detail: "network failed",
      canRetry: true,
    });
  });
});

describe("pane geometry clamping and reconnect backoff", () => {
  test("clamps pane geometry to even bounds including 390px mobile panes", () => {
    expect(clampDesktopGeometry(0, 800)).toBeNull();
    expect(clampDesktopGeometry(390, 800)).toEqual({ width: 390, height: 800 });
    expect(clampDesktopGeometry(679, 855)).toEqual({ width: 678, height: 854 });
    expect(clampDesktopGeometry(200, 200)).toEqual({ width: 320, height: 320 });
    expect(clampDesktopGeometry(5000, 3000)).toEqual({ width: 3840, height: 2160 });
  });

  test("ignores sub-threshold resize jitter", () => {
    expect(shouldResizeDesktop(null, { width: 680, height: 856 })).toBe(true);
    expect(shouldResizeDesktop({ width: 680, height: 856 }, { width: 682, height: 856 })).toBe(false);
    expect(shouldResizeDesktop({ width: 680, height: 856 }, { width: 688, height: 856 })).toBe(true);
  });

  test("computes bounded exponential reconnect delays", () => {
    expect(desktopReconnectDelayMs(0)).toBe(1000);
    expect(desktopReconnectDelayMs(1)).toBe(2000);
    expect(desktopReconnectDelayMs(2)).toBe(4000);
    expect(desktopReconnectDelayMs(5)).toBe(8000);
  });
});

describe("buildCloudSandboxWsUrl", () => {
  test("builds authenticated ws(s) URL for desktop and shell endpoints", () => {
    expect(
      buildCloudSandboxWsUrl("https://app.example.com/", "sbx_123", "desktop", {
        getAuthToken: () => "tok_abc",
        getWorkspaceId: () => "ws_1",
      }),
    ).toBe("wss://app.example.com/ws/cloud/sandboxes/sbx_123/desktop?token=tok_abc&workspaceId=ws_1");

    expect(
      buildCloudSandboxWsUrl("http://127.0.0.1:8618", "sbx_456", "shell", {
        getAuthToken: () => null,
        getWorkspaceId: () => null,
      }),
    ).toBe("ws://127.0.0.1:8618/ws/cloud/sandboxes/sbx_456/shell");
  });
});

describe("handleInboundRemoteClipboard (Finding #35)", () => {
  test("stores remote clipboard text in state without overwriting host clipboard", () => {
    let hostWrites = 0;
    const origNav = globalThis.navigator;
    Object.defineProperty(globalThis, "navigator", {
      configurable: true,
      value: {
        clipboard: {
          writeText: async () => {
            hostWrites += 1;
          },
        },
      },
    });
    try {
      let stored = "";
      handleInboundRemoteClipboard("untrusted sandbox clipboard text", (v) => {
        stored = v;
      });
      expect(stored).toBe("untrusted sandbox clipboard text");
      expect(hostWrites).toBe(0);

      handleInboundRemoteClipboard(undefined, (v) => {
        stored = v;
      });
      expect(stored).toBe("");
      expect(hostWrites).toBe(0);
    } finally {
      Object.defineProperty(globalThis, "navigator", {
        configurable: true,
        value: origNav,
      });
    }
  });
});
