import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { CoreProvider, createDefaultQueryClient, queryKeys, type DeviceFacts, type PairedDevice, type PlatformAdapter } from "@galaxia/core";
import { DeviceIllustration, RelayIllustration } from "./device-illustrations";
import { deviceFactsPending } from "@galaxia/core";
import { PairingConnected, PairingWaiting, deviceFactRows, deviceTargetId, osLabel } from "./device-pairing";

const WEB: PlatformAdapter = {
  isDesktop: false,
  os: "macos",
  apiBaseUrl: "http://127.0.0.1:8618",
  wsBaseUrl: "ws://127.0.0.1:8618",
  openExternal: () => undefined,
};

const MAC: PairedDevice = {
  nodeId: "device-1a2b",
  name: "Studio Mac",
  hostname: "studio.local",
  os: "darwin",
  arch: "arm64",
  kind: "device",
  access: "personal",
  online: true,
  createdAt: "2026-12-18T00:00:00Z",
};

const FACTS: DeviceFacts = {
  nodeId: "device-1a2b",
  online: true,
  probed: true,
  agents: [
    { harness: "claude-code", installed: true, version: "2.1.0" },
    { harness: "codex", installed: true },
    { harness: "opencode", installed: false },
  ],
  magpie: true,
  magpieChecked: true,
};

function render(node: React.ReactElement, facts?: DeviceFacts): string {
  const queryClient = createDefaultQueryClient();
  if (facts) queryClient.setQueryData(queryKeys.devices.facts(facts.nodeId), facts);
  return renderToStaticMarkup(
    React.createElement(CoreProvider, { platform: WEB, queryClient, autoConnectWorkspaceEvents: false, children: node }),
  );
}

describe("pairing feedback (TON-196)", () => {
  test("waiting: pixel loader, the line and one help line; no ring spinner", () => {
    const html = render(<PairingWaiting help="Run the command on the machine you want to add." />);
    expect(html).toContain('data-slot="pairing-waiting"');
    expect(html).toContain('data-slot="dot-grid-loader"');
    expect(html).toContain("Waiting for your device…");
    expect(html).toContain("Run the command on the machine you want to add.");
    expect(html).not.toContain("animate-spin");
  });

  test("connected: check, '<name> is connected', facts, Start a thread + Done", () => {
    const html = render(<PairingConnected device={MAC} onStartThread={() => undefined} onDone={() => undefined} />, FACTS);
    expect(html).toContain('data-slot="connected-check"');
    expect(html).toContain("Studio Mac is connected");
    expect(html).toContain("macOS · Apple silicon");
    expect(html).toContain("Claude Code, Codex");
    expect(html).toContain("Magpie");
    expect(html).toContain("Found");
    expect(html).toContain("Start a thread on Studio Mac");
    expect(html).toContain("Done");
    // The check honours reduced motion through the shared .galaxia-check-* classes.
    expect(html).toContain("galaxia-check-pop");
  });

  test("facts while the probe that runs on connect is pending: skeletons, not 'None'", () => {
    const rows = deviceFactRows(MAC, undefined);
    expect(rows.map((r) => r.label)).toEqual(["System", "Agents", "Magpie"]);
    expect(rows[1]).toMatchObject({ pending: true });
    expect(rows[2]).toMatchObject({ pending: true });
    const none = deviceFactRows(MAC, { ...FACTS, agents: [], magpie: false });
    expect(none[1]).toMatchObject({ value: "None found", muted: true });
    expect(none[2]).toMatchObject({ value: "Not found", muted: true });
  });

  test("SSH hosts show the host and agents, never a Magpie row", () => {
    const ssh: PairedDevice = { ...MAC, kind: "ssh", ssh: { host: "devbox.example.com", user: "ubuntu", port: 22, targetId: "tgt-ssh-1" } };
    const rows = deviceFactRows(ssh, { ...FACTS, magpie: false, magpieChecked: false });
    expect(rows.map((r) => r.label)).toEqual(["Host", "Agents"]);
    expect(rows[0]!.value).toBe("ubuntu@devbox.example.com");
    expect(deviceTargetId(ssh)).toBe("tgt-ssh-1");
    expect(deviceTargetId(MAC)).toBe("tgt-device-1a2b");
  });

  test("polling stops once there is nothing left to wait for (SSH, no relay, offline, a probe with no CLIs)", () => {
    expect(deviceFactsPending(undefined)).toBe(true);
    expect(deviceFactsPending({ ...FACTS, probed: false })).toBe(true);
    expect(deviceFactsPending({ ...FACTS, magpieChecked: false, magpieCheckable: true })).toBe(true);
    expect(deviceFactsPending({ ...FACTS, magpieChecked: false, magpieCheckable: false })).toBe(false);
    expect(deviceFactsPending({ ...FACTS, online: false, probed: false })).toBe(false);
    expect(deviceFactsPending({ ...FACTS, agents: [], probed: true })).toBe(false);
  });

  test("after the poll window, rows say what they have instead of 'Checking' forever", () => {
    const rows = deviceFactRows(MAC, { ...FACTS, probed: false, magpieChecked: false, magpieCheckable: true }, { settled: true });
    expect(rows.some((r) => r.pending)).toBe(false);
    expect(rows[1]).toMatchObject({ value: "Not checked yet", muted: true });
    const noRelay = deviceFactRows(MAC, { ...FACTS, magpieChecked: false, magpieCheckable: false });
    expect(noRelay.map((r) => r.label)).toEqual(["System", "Agents"]);
  });

  test("an offline device is 'added', never 'connected' with a green check", () => {
    const html = render(<PairingConnected device={{ ...MAC, online: false }} onDone={() => undefined} />, { ...FACTS, online: false });
    expect(html).toContain("Studio Mac was added");
    expect(html).not.toContain("is connected");
    expect(html).not.toContain('data-slot="connected-check"');
    expect(html).toContain('data-online="false"');
  });

  test("os labels", () => {
    expect(osLabel("darwin", "arm64")).toBe("macOS · Apple silicon");
    expect(osLabel("darwin", "amd64")).toBe("macOS");
    expect(osLabel("linux", "amd64")).toBe("Linux · x86-64");
    expect(osLabel("", "")).toBe("");
  });

  test("illustrations are monochrome strokes (currentColor), no fills of colour", () => {
    for (const kind of ["desktop", "cli", "ssh"] as const) {
      const html = renderToStaticMarkup(<DeviceIllustration kind={kind} />);
      expect(html).toContain(`data-kind="${kind}"`);
      expect(html).toContain('stroke="currentColor"');
      expect(html).not.toMatch(/#[0-9a-f]{3,6}/i);
    }
    expect(renderToStaticMarkup(<RelayIllustration />)).not.toMatch(/#[0-9a-f]{3,6}/i);
  });
});
