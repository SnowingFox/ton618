/**
 * An interactive shell tab:
 * - Cloud sandbox: `shell:<sandboxId>` (or `shell:<sandboxId>:<n>` for multiple shells, `shell:pending:<n>` while waking).
 * - Paired device / local node (TON-246): `shell:device:<nodeId>` (single session per thread+user).
 */
export type ShellTabId = `shell:${string}`;

const SHELL_TAB_PREFIX = "shell:";
const SHELL_PENDING_PREFIX = "pending:";
const SHELL_DEVICE_PREFIX = "device:";

export interface ParsedShellTabId {
  /** "cloud" for sandbox PTYs (TON-224), "device" for daemon/local PTYs (TON-246). */
  mode: "cloud" | "device";
  /** Empty while pending wake or for device shell tabs. */
  sandboxId: string;
  /** Set for device shell tabs (`shell:device:<nodeId>`), empty for cloud shell tabs. */
  nodeId: string;
  /** 1-based shell instance number (1 for device shells; 1..N for cloud sandboxes). */
  instance: number;
  /** True while waking/starting a cloud sandbox before a sandboxId exists. */
  pending: boolean;
}

export function shellTabId(sandboxId: string, instance = 1): ShellTabId {
  const clean = sandboxId.trim();
  return instance > 1 ? `${SHELL_TAB_PREFIX}${clean}:${instance}` : `${SHELL_TAB_PREFIX}${clean}`;
}

export function deviceShellTabId(nodeId: string): ShellTabId {
  const clean = nodeId.trim() || "local";
  return `${SHELL_TAB_PREFIX}${SHELL_DEVICE_PREFIX}${clean}`;
}

export function isShellTabId(tab: string): tab is ShellTabId {
  return tab.startsWith(SHELL_TAB_PREFIX) && tab.length > SHELL_TAB_PREFIX.length;
}

export function parseShellTabId(tab: string): ParsedShellTabId | null {
  if (!isShellTabId(tab)) return null;
  const rest = tab.slice(SHELL_TAB_PREFIX.length).trim();
  if (!rest) return null;
  if (rest.startsWith(SHELL_DEVICE_PREFIX)) {
    const nodeId = rest.slice(SHELL_DEVICE_PREFIX.length).trim();
    if (!nodeId) return null;
    return { mode: "device", sandboxId: "", nodeId, instance: 1, pending: false };
  }
  if (rest.startsWith(SHELL_PENDING_PREFIX)) {
    const n = Number.parseInt(rest.slice(SHELL_PENDING_PREFIX.length), 10);
    return {
      mode: "cloud",
      sandboxId: "",
      nodeId: "",
      instance: Number.isFinite(n) && n > 0 ? n : 1,
      pending: true,
    };
  }
  const sep = rest.lastIndexOf(":");
  if (sep > 0) {
    const maybeN = Number.parseInt(rest.slice(sep + 1), 10);
    if (Number.isFinite(maybeN) && maybeN > 1 && String(maybeN) === rest.slice(sep + 1)) {
      const id = rest.slice(0, sep).trim();
      if (!id) return null;
      return { mode: "cloud", sandboxId: id, nodeId: "", instance: maybeN, pending: false };
    }
  }
  return { mode: "cloud", sandboxId: rest, nodeId: "", instance: 1, pending: false };
}

/** Pick the next unused cloud shell tab id for a sandbox (first = `shell:<id>`, additional = `shell:<id>:2`, ...). */
export function nextShellTabId(
  openTabs: readonly string[],
  sandboxId: string | null | undefined,
): ShellTabId {
  const clean = sandboxId?.trim() ?? "";
  if (!clean) {
    let n = 1;
    while (openTabs.includes(`${SHELL_TAB_PREFIX}${SHELL_PENDING_PREFIX}${n}`)) n += 1;
    return `${SHELL_TAB_PREFIX}${SHELL_PENDING_PREFIX}${n}`;
  }
  if (!openTabs.includes(shellTabId(clean, 1))) {
    return shellTabId(clean, 1);
  }
  let n = 2;
  while (openTabs.includes(shellTabId(clean, n))) n += 1;
  return shellTabId(clean, n);
}

/**
 * Pure helper for opening/focusing the single device shell tab on a thread (TON-246).
 * Reuses an existing device shell tab or re-keys it in place when the thread's device changes.
 */
export function resolveDeviceShellTabChange<T extends string>(
  openTabs: readonly T[],
  activeTab: T,
  nodeId: string,
): { openTabs: T[]; activeTab: T; tabId: ShellTabId; unchanged: boolean } {
  const target = deviceShellTabId(nodeId) as unknown as T;
  if (openTabs.includes(target)) {
    return {
      openTabs: openTabs as T[],
      activeTab: target,
      tabId: target as unknown as ShellTabId,
      unchanged: activeTab === target,
    };
  }
  const existing = openTabs.find(
    (t) => isShellTabId(t) && parseShellTabId(t)?.mode === "device",
  );
  if (existing) {
    return {
      openTabs: openTabs.map((t) => (t === existing ? target : t)),
      activeTab: target,
      tabId: target as unknown as ShellTabId,
      unchanged: false,
    };
  }
  return {
    openTabs: [...openTabs, target],
    activeTab: target,
    tabId: target as unknown as ShellTabId,
    unchanged: false,
  };
}
