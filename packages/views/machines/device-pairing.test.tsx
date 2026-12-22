import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import {
  CoreProvider,
  SETUP_KEY_ERROR_MAX_BACKOFF_MS,
  SETUP_KEY_POLL_MS,
  Ton618ApiError,
  applyWorkspaceEventToQueryClient,
  createDefaultQueryClient,
  deviceFactsPending,
  isTerminalSetupKeyStatusError,
  queryKeys,
  setupKeyPollInterval,
  type DeviceFacts,
  type DeviceSetupKeyStatus,
  type PairedDevice,
  type PlatformAdapter,
} from "@ton618/core";
import { DeviceIllustration, RelayIllustration } from "./device-illustrations";
import { CliPairingWatcher } from "./desktop-device-cards";
import { EarlierDeviceNotice, earlierDevicePrompt } from "./earlier-device-notice";
import { OnboardingCliPairing } from "../onboarding/onboarding-device-step";
import {
  PairingConnected,
  PairingWaiting,
  deviceFactRows,
  deviceTargetId,
  osLabel,
  resolveSetupKeyStatus,
} from "./device-pairing";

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

function render(
  node: React.ReactElement,
  facts?: DeviceFacts,
  entries: Array<[readonly unknown[], unknown]> = [],
): string {
  const queryClient = createDefaultQueryClient();
  if (facts) queryClient.setQueryData(queryKeys.devices.facts(facts.nodeId), facts);
  for (const [key, data] of entries) {
    queryClient.setQueryData(key, data);
  }
  return renderToStaticMarkup(
    React.createElement(CoreProvider, { platform: WEB, queryClient, autoConnectWorkspaceEvents: false, children: node }),
  );
}

describe("approving a computer that was here before (TON-367)", () => {
  const refused = (hostname: string) =>
    new Ton618ApiError("confirm", {
      status: 409,
      code: "confirm_earlier_device",
      details: { earlierDevice: { nodeId: "device-old", name: "Studio Mac", hostname: "studio.local" }, hostname },
    });
  test("names the device; both host names only when they differ", () => {
    const same = render(<EarlierDeviceNotice prompt={earlierDevicePrompt(refused("STUDIO.local"))!} />);
    expect(same).toContain("This is Studio Mac, paired before.");
    expect(same).not.toContain("earlier-device-hosts");
    const other = render(<EarlierDeviceNotice prompt={earlierDevicePrompt(refused("other-mac"))!} />);
    expect(other).toContain("studio.local");
    expect(other).toContain("other-mac");
  });
  test("any other refusal is not a confirmation", () => {
    expect(earlierDevicePrompt(new Ton618ApiError("no", { status: 409, code: "pairing_not_pending" }))).toBeNull();
    expect(earlierDevicePrompt(new Ton618ApiError("no", { status: 409, code: "confirm_earlier_device" }))).toBeNull();
    expect(earlierDevicePrompt(new Error("offline"))).toBeNull();
  });
});

describe("a computer added again (TON-367)", () => {
  const again = (reason: "old_daemon" | "no_proof"): PairedDevice => ({
    ...MAC,
    addedAgain: { nodeId: "device-old", name: "Studio Mac", reason, ...(reason === "old_daemon" ? { updateTo: "v0.2.8" } : {}) },
  });
  test("an old daemon is asked to update, and the projects have a way back", () => {
    const html = render(<PairingConnected device={again("old_daemon")} />, FACTS);
    expect(html).toContain('data-slot="device-added-again"');
    expect(html).toContain("too old");
    expect(html).toContain("Update it to v0.2.8 or newer");
    expect(html).toContain("Add a machine");
  });
  test("no proof: no update advice; a normal pairing shows nothing", () => {
    const html = render(<PairingConnected device={again("no_proof")} />, FACTS);
    expect(html).toContain("Add a machine");
    expect(html).not.toContain("Update it");
    expect(render(<PairingConnected device={MAC} />, FACTS)).not.toContain("device-added-again");
  });
});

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
    // The check honours reduced motion through the shared .ton-check-* classes.
    expect(html).toContain("ton-check-pop");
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

  test("already-connected setup key resolves the dialog to the existing device instead of waiting (TON-334)", () => {
    const pendingStatus: DeviceSetupKeyStatus = {
      id: "sk-pending",
      status: "pending",
      expiresAt: "2026-12-21T20:00:00Z",
    };
    const alreadyStatus: DeviceSetupKeyStatus = {
      id: "sk-existing",
      status: "already_paired",
      alreadyPaired: true,
      nodeId: MAC.nodeId,
      device: MAC,
      expiresAt: "2026-12-21T20:00:00Z",
    };
    const pairedStatus: DeviceSetupKeyStatus = {
      id: "sk-fresh",
      status: "paired",
      alreadyPaired: false,
      nodeId: MAC.nodeId,
      device: MAC,
      expiresAt: "2026-12-21T20:00:00Z",
    };

    expect(resolveSetupKeyStatus(pendingStatus, [MAC])).toBeNull();
    expect(resolveSetupKeyStatus({ ...pendingStatus, status: "expired" }, [MAC])).toBeNull();
    expect(resolveSetupKeyStatus(alreadyStatus, [{ ...MAC, name: "Studio Mac Live" }])).toEqual({
      device: { ...MAC, name: "Studio Mac Live" },
      alreadyConnected: true,
    });
    expect(resolveSetupKeyStatus(pairedStatus, undefined)).toEqual({
      device: MAC,
      alreadyConnected: false,
    });

    // Pending key keeps showing "Waiting for your device…".
    const waitingHtml = render(
      <CliPairingWatcher open setupKeyId="sk-pending" fresh={null} onDone={() => undefined} onStartThread={() => undefined} />,
      FACTS,
      [[queryKeys.devices.setupKey("sk-pending"), pendingStatus]],
    );
    expect(waitingHtml).toContain('data-slot="pairing-waiting"');
    expect(waitingHtml).toContain("Waiting for your device…");

    // Resolved against an already-registered device: shows the existing-device copy + facts + actions.
    const existingHtml = render(
      <CliPairingWatcher open setupKeyId="sk-existing" fresh={null} onDone={() => undefined} onStartThread={() => undefined} />,
      FACTS,
      [
        [queryKeys.devices.setupKey("sk-existing"), alreadyStatus],
        [queryKeys.devices.list(), [MAC]],
      ],
    );
    expect(existingHtml).toContain('data-slot="pairing-connected"');
    expect(existingHtml).toContain('data-already-connected="true"');
    expect(existingHtml).toContain("This computer is already connected as Studio Mac");
    expect(existingHtml).toContain("macOS · Apple silicon");
    expect(existingHtml).toContain("Claude Code, Codex");
    expect(existingHtml).toContain("Start a thread on Studio Mac");
    expect(existingHtml).toContain("Done");
    expect(existingHtml).not.toContain("Waiting for your device…");

    // Resolved against a newly paired device (--force, revoked node, or switched account): standard connected copy.
    const freshHtml = render(
      <CliPairingWatcher open setupKeyId="sk-fresh" fresh={null} onDone={() => undefined} onStartThread={() => undefined} />,
      FACTS,
      [[queryKeys.devices.setupKey("sk-fresh"), pairedStatus]],
    );
    expect(freshHtml).toContain("Studio Mac is connected");
    expect(freshHtml).not.toContain("already connected");

    // Onboarding CLI step covers both cases too: same-account already paired AND switched-account new pairing.
    const onboardingWaitingHtml = render(
      <OnboardingCliPairing device={null} setupKeyId="sk-pending" />,
      FACTS,
      [[queryKeys.devices.setupKey("sk-pending"), pendingStatus]],
    );
    expect(onboardingWaitingHtml).toContain("Waiting for your device…");

    const onboardingExistingHtml = render(
      <OnboardingCliPairing device={null} setupKeyId="sk-existing" />,
      FACTS,
      [
        [queryKeys.devices.setupKey("sk-existing"), alreadyStatus],
        [queryKeys.devices.list(), [MAC]],
      ],
    );
    expect(onboardingExistingHtml).toContain("This computer is already connected as Studio Mac");
    expect(onboardingExistingHtml).toContain('data-already-connected="true"');
    expect(onboardingExistingHtml).not.toContain("Waiting for your device…");

    const onboardingSwitchedHtml = render(
      <OnboardingCliPairing device={null} setupKeyId="sk-fresh" />,
      FACTS,
      [[queryKeys.devices.setupKey("sk-fresh"), pairedStatus]],
    );
    expect(onboardingSwitchedHtml).toContain("Studio Mac is connected");
    expect(onboardingSwitchedHtml).not.toContain("already connected");

    // M4: unrelated fresh device must NOT complete a pending CLI dialog when setupKeyId is present.
    const unrelated: PairedDevice = { ...MAC, nodeId: "device-other", name: "Other Mac" };
    const cliUnrelatedHtml = render(
      <CliPairingWatcher open setupKeyId="sk-pending" allowListFallback={false} fresh={unrelated} />,
      FACTS,
      [[queryKeys.devices.setupKey("sk-pending"), pendingStatus]],
    );
    expect(cliUnrelatedHtml).toContain("Waiting for your device…");
    expect(cliUnrelatedHtml).not.toContain("Other Mac");

    const onboardingUnrelatedHtml = render(
      <OnboardingCliPairing device={unrelated} allowListFallback={false} setupKeyId="sk-pending" />,
      FACTS,
      [[queryKeys.devices.setupKey("sk-pending"), pendingStatus]],
    );
    expect(onboardingUnrelatedHtml).toContain("Waiting for your device…");
    expect(onboardingUnrelatedHtml).not.toContain("Other Mac");

    // L2: offline already-paired device says "already paired", never contradicting "Offline right now".
    const offlineAlreadyHtml = render(
      <PairingConnected device={{ ...MAC, online: false }} alreadyConnected onDone={() => undefined} />,
      { ...FACTS, online: false },
    );
    expect(offlineAlreadyHtml).toContain("This computer is already paired as Studio Mac");
    expect(offlineAlreadyHtml).not.toContain("already connected");
    expect(offlineAlreadyHtml).toContain("Offline right now");

    // M6: transient 5xx/429/network errors keep bounded polling backoff; terminal 4xx stops polling
    // and expired/failed status renders an explicit recovery action.
    expect(isTerminalSetupKeyStatusError({ status: 503 })).toBe(false);
    expect(isTerminalSetupKeyStatusError({ status: 429 })).toBe(false);
    expect(isTerminalSetupKeyStatusError(new Error("network down"))).toBe(false);
    expect(isTerminalSetupKeyStatusError({ status: 404 })).toBe(true);
    expect(isTerminalSetupKeyStatusError({ status: 403 })).toBe(true);

    expect(
      setupKeyPollInterval({ state: { status: "error", error: { status: 503 }, errorUpdateCount: 1 } }),
    ).toBe(SETUP_KEY_POLL_MS);
    expect(
      setupKeyPollInterval({ state: { status: "error", error: { status: 503 }, errorUpdateCount: 2 } }),
    ).toBe(SETUP_KEY_POLL_MS * 2);
    expect(
      setupKeyPollInterval({ state: { status: "error", error: { status: 503 }, errorUpdateCount: 10 } }),
    ).toBe(SETUP_KEY_ERROR_MAX_BACKOFF_MS);
    expect(
      setupKeyPollInterval({ state: { status: "error", error: { status: 404 }, errorUpdateCount: 1 } }),
    ).toBe(false);
    expect(
      setupKeyPollInterval({ state: { status: "success", data: alreadyStatus, errorUpdateCount: 0 } }),
    ).toBe(false);

    const expiredHtml = render(
      <CliPairingWatcher
        open
        setupKeyId="sk-expired"
        fresh={null}
        onRenewKey={() => undefined}
      />,
      FACTS,
      [[queryKeys.devices.setupKey("sk-expired"), { ...pendingStatus, id: "sk-expired", status: "expired" }]],
    );
    expect(expiredHtml).toContain("This setup key expired.");
    expect(expiredHtml).toContain("New command");

    // Realtime device.pairing event invalidates open setup-key status queries immediately.
    const qc = createDefaultQueryClient();
    qc.setQueryData(queryKeys.devices.setupKey("sk-pending"), pendingStatus);
    expect(qc.getQueryState(queryKeys.devices.setupKey("sk-pending"))?.isInvalidated).toBe(false);
    applyWorkspaceEventToQueryClient(qc, { type: "device.pairing" });
    expect(qc.getQueryState(queryKeys.devices.setupKey("sk-pending"))?.isInvalidated).toBe(true);
  });
});
