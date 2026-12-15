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
