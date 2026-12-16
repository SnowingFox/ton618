import type { PairedDevice, PlatformDesktopConnection } from "@ton618/core";
import type { SetupStateKind } from "@ton618/ui";

/** Docs page for adding a headless computer from a terminal (the CLI path lives only there). */
export const DEVICE_TERMINAL_DOCS_URL =
  "https://docs-ton618.ai-skills.sh/docs/workspace/devices#add-a-device";

/**
 * The "This Mac" row inside the desktop app's Add a device dialog (TON-146 R3): one state, one
 * action. `conn` is undefined while the desktop bridge answers.
 */
export interface ThisComputerView {
  state: SetupStateKind;
  label: string;
  detail?: string;
  action: "add" | "sign_in" | null;
}

export function resolveThisComputerView(
  conn: PlatformDesktopConnection | null | undefined,
  device: Pick<PairedDevice, "access" | "online"> | undefined,
  opts: { busy?: boolean; computer?: string } = {},
): ThisComputerView {
  const computer = opts.computer ?? "this Mac";
  if (conn === undefined) return { state: "detecting", label: "Checking", action: null };
  if (conn === null) {
    return { state: "error", label: `Couldn't read ${computer}`, detail: "restart the app", action: null };
  }
  if (opts.busy) return { state: "working", label: "Adding", action: null };
  if (conn.mode === "local") {
    return { state: "connected", label: "Added", detail: "as Local Machine", action: null };
  }
  if (!conn.signedIn) {
    return { state: "signed_out", label: "Signed out", detail: "sign in to add it", action: "sign_in" };
  }
  if (device) {
    return {
      state: device.online ? "connected" : "offline",
      label: device.online ? "Added" : "Added · offline",
      detail: device.access === "shared" ? "Shared" : "Personal",
      action: null,
    };
  }
  return { state: "found", label: "Not added yet", action: "add" };
}

/** A paired device's state for its row. */
export function deviceSetupState(
  device: Pick<PairedDevice, "online" | "lastSeenAt">,
): { state: SetupStateKind; label: string } {
  return device.online ? { state: "connected", label: "Online" } : { state: "offline", label: "Offline" };
}

/** How a device stays online, in the row's words (TON-143 `runsAs`). */
export const RUNS_AS_LABEL: Record<NonNullable<PairedDevice["runsAs"]>, string> = {
  service: "Background service",
  desktop: "Desktop app",
  terminal: "Terminal only",
  ssh: "SSH",
};

export interface DeviceRowView {
  state: SetupStateKind;
  label: string;
  /** Muted text after the label: how it runs (online) or when it was last seen (offline). */
  detail?: string;
  /** The one way back, once it has been offline a while: an app to open or a command to run. */
  fix?:
    | { kind: "open_app"; label: string }
    | { kind: "command"; command: string }
    | { kind: "add_key"; label: string };
  /** A foreground run stops with its terminal, logout or reboot: say so while it is online. */
  fragile: boolean;
}

/**
 * One paired device's row (TON-146 R2 + TON-143). Online: "Online · Background service".
 * Offline for a while: "Offline · last seen 2h ago" plus one fix (Open TON 618, or
 * `ton618-daemon start`). Pool hosts keep "Hosts cloud machines".
 */
export function deviceRowView(
  device: Pick<PairedDevice, "online" | "lastSeenAt" | "runsAs" | "kind" | "revokedAt" | "ssh">,
  hint: { lastSeen: string; fix: "Open Ton618" | "ton618-daemon start" } | null,
  seenAgo?: string,
): DeviceRowView {
  if (device.kind === "ssh") return sshHostRowView(device.ssh, device.online);
  const runs = device.runsAs ? RUNS_AS_LABEL[device.runsAs] : undefined;
  if (device.online) {
    return {
      state: "connected",
      label: "Online",
      detail: device.kind === "pool" ? "Hosts cloud machines" : runs,
      fragile: device.runsAs === "terminal",
    };
  }
  if (hint) {
    return {
      state: "offline",
      label: "Offline",
      detail: hint.lastSeen ? `last seen ${hint.lastSeen}` : undefined,
      fix:
        hint.fix === "Open Ton618"
          ? { kind: "open_app", label: "Open TON 618 on it" }
          : { kind: "command", command: "ton618-daemon start" },
      fragile: false,
    };
  }
  return {
    state: "offline",
    label: "Offline",
    detail: seenAgo ? `seen ${seenAgo}` : undefined,
    fragile: false,
  };
}

/**
 * An SSH host's row (TON-160): "Online · SSH"; "Needs a key · Add key" for a host with no stored
 * key (one from ~/.ssh/config before); otherwise the short reason it can't connect, with Replace
 * key when the key or host key is the problem.
 */
export function sshHostRowView(
  ssh: PairedDevice["ssh"],
  online: boolean,
): DeviceRowView {
  if (!ssh || ssh.needsKey) {
    return {
      state: "missing",
      label: "Needs a key",
      fix: { kind: "add_key", label: "Add key" },
      fragile: false,
    };
  }
  if (online) return { state: "connected", label: "Online", detail: "SSH", fragile: false };
  const err = ssh.error?.trim();
  if (err === "Key not accepted" || err === "Host key changed") {
    return { state: "error", label: err, fix: { kind: "add_key", label: "Replace key" }, fragile: false };
  }
  return {
    state: "offline",
    label: "Offline",
    detail: err && err !== "ssh connected" ? sshReason(err) : "SSH",
    fragile: false,
  };
}

/** Keep a row's reason to a few words; long transport errors become "can't reach host". */
function sshReason(err: string): string {
  if (err === "Can't reach host" || err.length <= 28) return err.toLowerCase().startsWith("can't") ? err.toLowerCase() : err;
  return "can't reach host";
}

/** `user@host[:port]` for an SSH host's second line. */
export function sshHostAddress(ssh: PairedDevice["ssh"]): string {
  if (!ssh) return "";
  return `${ssh.user ? `${ssh.user}@` : ""}${ssh.host}${ssh.port && ssh.port !== 22 ? `:${ssh.port}` : ""}`;
}
