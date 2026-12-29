import { isDocumentTabId } from "./document-tab-ids";

/** An issue opened as its own closable tab: `issue:<id or code>`. */
export type IssueTabId = `issue:${string}`;

/** A side chat opened as its own closable tab: `side:<sideId>`. */
export type SideTabId = `side:${string}`;

/** A captain flow opened as its own closable tab: `flow:<id or code>`. */
export type FlowTabId = `flow:${string}`;

/** A remote desktop tab for a cloud sandbox: `desktop:<sandboxId>` (`desktop:new` before wake). */
export type DesktopTabId = `desktop:${string}`;

const ISSUE_TAB_PREFIX = "issue:";
const SIDE_TAB_PREFIX = "side:";
const FLOW_TAB_PREFIX = "flow:";
const DESKTOP_TAB_PREFIX = "desktop:";

/** Placeholder id for a Desktop tab while its cloud sandbox is waking/starting. */
export const DESKTOP_PENDING_SANDBOX_ID = "new";

export function desktopTabId(sandboxId: string): DesktopTabId {
  return `${DESKTOP_TAB_PREFIX}${sandboxId.trim() || DESKTOP_PENDING_SANDBOX_ID}`;
}

export function isDesktopTabId(tab: string): tab is DesktopTabId {
  return tab.startsWith(DESKTOP_TAB_PREFIX) && tab.length > DESKTOP_TAB_PREFIX.length;
}

/** The sandbox id of a desktop tab (or `"new"` while waking), or null for any other tab. */
export function parseDesktopTabId(tab: string): string | null {
  if (!isDesktopTabId(tab)) return null;
  return tab.slice(DESKTOP_TAB_PREFIX.length) || null;
}

/**
 * Stable React key / ErrorBoundary reset key for the workspace panel's tab body.
 * Desktop tabs transition in place (`desktop:new` -> `desktop:<sandboxId>`, or stale -> replacement
 * sandbox id) while `DesktopTab` is mid-wake/connect; collapsing all desktop tab ids to `"desktop"`
 * keeps the mounted subtree alive across sandbox id resolution (TON-294).
 */
export function workspacePanelTabBodyKey(tab: string): string {
  // Documents share one body: the tree beside them stays as it is when the next file opens.
  if (isDocumentTabId(tab)) return "document";
  return isDesktopTabId(tab) ? "desktop" : tab;
}

export function flowTabId(flowIdOrCode: string): FlowTabId {
  return `${FLOW_TAB_PREFIX}${flowIdOrCode.trim()}`;
}

export function isFlowTabId(tab: string): tab is FlowTabId {
  return tab.startsWith(FLOW_TAB_PREFIX) && tab.length > FLOW_TAB_PREFIX.length;
}

/** The flow id or code of a flow tab, or null for any other tab. */
export function parseFlowTabId(tab: string): string | null {
  if (!isFlowTabId(tab)) return null;
  return tab.slice(FLOW_TAB_PREFIX.length) || null;
}

export function issueTabId(issueIdOrCode: string): IssueTabId {
  return `${ISSUE_TAB_PREFIX}${issueIdOrCode.trim()}`;
}

export function isIssueTabId(tab: string): tab is IssueTabId {
  return tab.startsWith(ISSUE_TAB_PREFIX) && tab.length > ISSUE_TAB_PREFIX.length;
}

/** The issue id or code of an issue tab, or null for any other tab. */
export function parseIssueTabId(tab: string): string | null {
  if (!isIssueTabId(tab)) return null;
  return tab.slice(ISSUE_TAB_PREFIX.length) || null;
}

export function sideTabId(sideId: string): SideTabId {
  return `${SIDE_TAB_PREFIX}${sideId.trim()}`;
}

export function isSideTabId(tab: string): tab is SideTabId {
  return tab.startsWith(SIDE_TAB_PREFIX) && tab.length > SIDE_TAB_PREFIX.length;
}

/** The side chat id of a side tab, or null for any other tab. */
export function parseSideTabId(tab: string): string | null {
  if (!isSideTabId(tab)) return null;
  return tab.slice(SIDE_TAB_PREFIX.length) || null;
}
