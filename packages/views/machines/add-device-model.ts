import type { PairedDevice, PlatformDesktopConnection } from "@galaxia/core";
import type { SetupStateKind } from "@galaxia/ui";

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
 * Offline for a while: "Offline · last seen 2h ago" plus one fix (Open Galaxia, or
 * `galaxia-daemon start`). Pool hosts (they hosted the retired docker machines) read "Shared device".
 */
export function deviceRowView(
  device: Pick<PairedDevice, "online" | "lastSeenAt" | "runsAs" | "kind" | "revokedAt" | "ssh">,
  hint: { lastSeen: string; fix: "Open Galaxia" | "galaxia-daemon start" } | null,
  seenAgo?: string,
): DeviceRowView {
  if (device.kind === "ssh") return sshHostRowView(device.ssh, device.online);
  const runs = device.runsAs ? RUNS_AS_LABEL[device.runsAs] : undefined;
  if (device.online) {
    return {
      state: "connected",
      label: "Online",
      detail: device.kind === "pool" ? "Shared device" : runs,
      fragile: device.runsAs === "terminal",
    };
  }
  if (hint) {
    return {
      state: "offline",
      label: "Offline",
      detail: hint.lastSeen ? `last seen ${hint.lastSeen}` : undefined,
      fix:
        hint.fix === "Open Galaxia"
          ? { kind: "open_app", label: "Open Galaxia on it" }
          : { kind: "command", command: "galaxia-daemon start" },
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

/** "v0.2.1" for a version that may or may not carry the v. */
export function displayVersion(v: string | undefined): string {
  const s = (v ?? "").trim();
  return /^\d+\.\d+\.\d+/.test(s) ? `v${s}` : s;
}

/**
 * The quiet update line on a device row (TON-198): nothing while it is current; "Update
 * available · v0.2.2" with Update now when it updates itself; "Updating…" while it downloads or
 * waits for its agents; "Updated to v0.2.2" for a day after. `action` says whether Update now
 * (owner/admin only, checked by the caller) applies.
 */
export interface DeviceUpdateView {
  text: string;
  /** Shimmer: work in progress. */
  busy: boolean;
  /** Muted warning tone (a failed update or a rollback). */
  tone: "muted" | "warn";
  title?: string;
  action: boolean;
}

const UPDATED_FOR_MS = 24 * 60 * 60 * 1000;

export function deviceUpdateView(
  device: Pick<PairedDevice, "online" | "kind" | "version" | "update">,
  now: number = Date.now(),
): DeviceUpdateView | null {
  const u = device.update;
  // Offline: nothing to act on; it checks by itself once it is back.
  if (!u || device.kind === "ssh" || !device.online) return null;
  const latest = displayVersion(u.latest || u.version);
  const target = displayVersion(u.version || u.latest);
  const action = Boolean(u.canUpdate);
  switch (u.state) {
    case "checking":
      return action ? { text: "Checking for updates…", busy: true, tone: "muted", action: false } : null;
    case "downloading":
      return { text: target ? `Updating to ${target}…` : "Updating…", busy: true, tone: "muted", action: false };
    case "installed":
      return {
        text: target ? `Updating to ${target}…` : "Updating…",
        busy: true,
        tone: "muted",
        title: "Installed. It restarts on the new version once no agent is running there.",
        action: false,
      };
    case "updated": {
      const at = u.at ? Date.parse(u.at) : NaN;
      if (!Number.isNaN(at) && now - at > UPDATED_FOR_MS) return null;
      const v = displayVersion(device.version || u.version);
      return v ? { text: `Updated to ${v}`, busy: false, tone: "muted", title: u.message ? `Updated ${u.message}` : undefined, action: false } : null;
    }
    case "failed":
      return {
        text: latest ? `Update to ${latest} failed` : "Update failed",
        busy: false,
        tone: "warn",
        title: u.message ? `${u.message}. It tries again later.` : "It tries again later.",
        action,
      };
    case "rolled_back":
      return {
        text: `Went back from ${target || "the new version"}`,
        busy: false,
        tone: "warn",
        title: u.message || undefined,
        action,
      };
    case "available":
      if (!latest) return null;
      if (action || u.mode === "auto") {
        return { text: `Update available · ${latest}`, busy: false, tone: "muted", title: u.message || undefined, action };
      }
      return {
        text: `Update available · ${latest}`,
        busy: false,
        tone: "muted",
        title: UPDATE_HINT[u.mode ?? "legacy"],
        action: false,
      };
    default:
      return null;
  }
}

/** Why a device with a newer version available can't be updated from here. */
const UPDATE_HINT: Record<NonNullable<PairedDeviceUpdateMode> | "legacy", string> = {
  auto: "",
  desktop: "The desktop app on that computer updates it.",
  off: "Updates are off there (GALAXIA_DAEMON_AUTO_UPDATE=0). Run galaxia-daemon update on it.",
  managed: "Installed by a package manager there; update it with that.",
  dev: "It runs a development build.",
  terminal: "It runs in a terminal. Run galaxia-daemon update on it.",
  legacy: "Its daemon is too old to update itself. Run the install command from Add a device on it once.",
};

type PairedDeviceUpdateMode = NonNullable<PairedDevice["update"]>["mode"];
