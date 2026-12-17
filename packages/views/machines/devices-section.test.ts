import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { CoreProvider, createDefaultQueryClient, queryKeys, type DesktopDownloadInfo, type PlatformAdapter } from "@ton618/core";
import { isDeviceTarget } from "../devboxes/devbox-utils";
import {
  DEVICE_TERMINAL_DOCS_URL,
  deviceRowView,
  deviceSetupState,
  resolveThisComputerView,
  sshHostAddress,
} from "./add-device-model";
import { DesktopDownloadCard, normalizePairCode } from "./devices-section";
import { addDeviceRows } from "./add-device-picker";

const WEB: PlatformAdapter = {
  isDesktop: false,
  os: "macos",
  apiBaseUrl: "http://127.0.0.1:8618",
  wsBaseUrl: "ws://127.0.0.1:8618",
  openExternal: () => undefined,
};

/** A server that hosts its own build (GET /api/desktop/download). */
const HOSTED: DesktopDownloadInfo = {
  source: "server",
  version: "0.2.2",
  productName: "Acme Internal",
  assets: [
    { os: "macos", arch: "arm64", kind: "dmg", name: "acme-0.2.2-mac-arm64.dmg", url: "https://int.example/downloads/desktop/acme-0.2.2-mac-arm64.dmg" },
  ],
  pageUrl: "https://int.example/downloads/desktop/",
  serverUrl: "https://int.example",
  installScriptUrl: "https://int.example/install.sh",
};

function renderCard(platform: PlatformAdapter, info?: DesktopDownloadInfo): string {
  const queryClient = createDefaultQueryClient();
  if (info) queryClient.setQueryData(queryKeys.desktopDownload(), info);
  return renderToStaticMarkup(
    React.createElement(CoreProvider, {
      platform,
      queryClient,
      autoConnectWorkspaceEvents: false,
      children: React.createElement(DesktopDownloadCard),
    }),
  );
}

describe("Add a device", () => {
  test("pair codes match case-insensitively, with or without the dash", () => {
    expect(normalizePairCode("abcd-2345")).toBe("ABCD2345");
    expect(normalizePairCode("ABCD2345")).toBe("ABCD2345");
    expect(normalizePairCode(" abcd 2345 ")).toBe("ABCD2345");
    expect(normalizePairCode(null)).toBe("");
  });

  test("a device target is tgt-<node id> and never a cloud machine's", () => {
    expect(isDeviceTarget({ id: "tgt-device-1a2b3c4d", nodeId: "device-1a2b3c4d" })).toBe(true);
    expect(isDeviceTarget({ id: "local-target", nodeId: "local-node" })).toBe(false);
    expect(
      isDeviceTarget({ id: "tgt-device-1a2b3c4d", nodeId: "device-1a2b3c4d", machineId: "m1" }),
    ).toBe(false);
  });

  test("the web card is this server's desktop download, never a terminal command", () => {
    const html = renderCard(WEB, HOSTED);
    expect(html).toContain('data-slot="desktop-download"');
    expect(html).toContain("Acme Internal Desktop");
    // Bun's navigator is not a desktop browser, so the card links the server's download page.
    expect(html).toContain("Download Acme Internal Desktop");
    expect(html).toContain("https://int.example/downloads/desktop/");
    expect(html).not.toContain("github.com");
    expect(html).not.toContain("install.sh");
    expect(html).not.toContain("ton618-daemon");
  });

  test("while the server answers, the card keeps its size with a skeleton", () => {
    const html = renderCard(WEB);
    expect(html).toContain('data-slot="skeleton"');
    expect(html).not.toContain("github.com");
  });

  test("the picker offers the desktop app, the command line and SSH", () => {
    const web = addDeviceRows({ isDesktop: false, productName: "Acme Internal", version: "0.2.2" });
    expect(web.map((r) => r.id)).toEqual(["desktop", "cli", "ssh"]);
    expect(web[0]).toMatchObject({ label: "Acme Internal Desktop", hint: "Download · 0.2.2" });
    const app = addDeviceRows({ isDesktop: true, os: "macos" });
    expect(app[0]).toMatchObject({ label: "Add this Mac", hint: "One click, stays connected" });
    expect(app[1]!.label).toBe("Command line");
  });

  test("terminal setup is a docs link only", () => {
    expect(DEVICE_TERMINAL_DOCS_URL).toBe(
      "https://docs-ton618.ai-skills.sh/docs/workspace/devices#add-a-device",
    );
  });

  test("This Mac: one state and at most one action", () => {
    expect(resolveThisComputerView(undefined, undefined).state).toBe("detecting");
    expect(
      resolveThisComputerView({ mode: "local", remoteUrl: "", signedIn: false }, undefined),
    ).toMatchObject({ state: "connected", action: null });
    expect(
      resolveThisComputerView({ mode: "remote", remoteUrl: "x", signedIn: false }, undefined),
    ).toMatchObject({ state: "signed_out", action: "sign_in" });
    expect(
      resolveThisComputerView({ mode: "remote", remoteUrl: "x", signedIn: true }, undefined),
    ).toMatchObject({ state: "found", action: "add" });
    expect(
      resolveThisComputerView(
        { mode: "remote", remoteUrl: "x", signedIn: true, nodeId: "n1" },
        { access: "shared", online: true },
      ),
    ).toMatchObject({ state: "connected", label: "Added", detail: "Shared", action: null });
    expect(
      resolveThisComputerView({ mode: "remote", remoteUrl: "x", signedIn: true }, undefined, {
        busy: true,
      }).state,
    ).toBe("working");
  });

  test("device rows read Online / Offline", () => {
    expect(deviceSetupState({ online: true })).toEqual({ state: "connected", label: "Online" });
    expect(deviceSetupState({ online: false })).toEqual({ state: "offline", label: "Offline" });
  });

  test("device row: how it runs while online, one fix once it has been offline a while", () => {
    expect(deviceRowView({ online: true, runsAs: "service", kind: "device" }, null)).toMatchObject({
      state: "connected",
      label: "Online",
      detail: "Background service",
      fragile: false,
    });
    expect(deviceRowView({ online: true, runsAs: "terminal", kind: "device" }, null)).toMatchObject({
      detail: "Terminal only",
      fragile: true,
    });
    expect(deviceRowView({ online: true, runsAs: "service", kind: "pool" }, null).detail).toBe(
      "Hosts cloud machines",
    );
    expect(deviceRowView({ online: true, kind: "device" }, null).detail).toBeUndefined();
    expect(
      deviceRowView(
        { online: false, runsAs: "desktop", kind: "device" },
        { lastSeen: "2h ago", fix: "Open Ton618" },
      ),
    ).toMatchObject({
      state: "offline",
      detail: "last seen 2h ago",
      fix: { kind: "open_app", label: "Open TON 618 on it" },
    });
    expect(
      deviceRowView(
        { online: false, runsAs: "service", kind: "device" },
        { lastSeen: "3d ago", fix: "ton618-daemon start" },
      ).fix,
    ).toEqual({ kind: "command", command: "ton618-daemon start" });
    expect(deviceRowView({ online: false, kind: "device" }, null, "1m ago")).toMatchObject({
      detail: "seen 1m ago",
    });
  });
});

describe("SSH host rows (TON-160)", () => {
  test("an SSH host reads like any device, with its own words", () => {
    const ssh = { host: "gpu.example.com", port: 2222, user: "dev" };
    expect(deviceRowView({ online: true, kind: "ssh", runsAs: "ssh", ssh }, null)).toMatchObject({
      state: "connected",
      label: "Online",
      detail: "SSH",
    });
    expect(deviceRowView({ online: false, kind: "ssh", ssh: { host: "cn", needsKey: true } }, null)).toMatchObject({
      state: "missing",
      label: "Needs a key",
      fix: { kind: "add_key", label: "Add key" },
    });
    expect(
      deviceRowView({ online: false, kind: "ssh", ssh: { ...ssh, error: "Host key changed" } }, null),
    ).toMatchObject({ state: "error", label: "Host key changed", fix: { kind: "add_key", label: "Replace key" } });
    expect(
      deviceRowView({ online: false, kind: "ssh", ssh: { ...ssh, error: "Can't reach host" } }, null),
    ).toMatchObject({ state: "offline", label: "Offline", detail: "can't reach host" });
    expect(sshHostAddress(ssh)).toBe("dev@gpu.example.com:2222");
    expect(sshHostAddress({ host: "h", port: 22, user: "u" })).toBe("u@h");
  });
});
