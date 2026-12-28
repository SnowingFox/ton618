/**
 * The light grey fill of every Overview section header bar (Flows, Needs you, In progress, Threads,
 * Pull requests, Drive, Memory, Integrations, Outcomes, Subagents, Stack) and of its loading
 * placeholder. One value, so the bars can't drift apart (TON-357).
 */
export const SECTION_BAR = "bg-secondary";

/** The fill of a bar that is itself a button. */
export const SECTION_BAR_INTERACTIVE = "bg-secondary hover:bg-secondary-hover";

/** The calm, spacious layout of the search + unified list page behind "+". The Overview keeps the bars above. */
export const PANEL_HOME_LAYOUT = "ton-panel-home flex min-w-0 flex-col gap-2 px-3 py-3";
export const PANEL_HOME_BAR = "flex h-7 shrink-0 items-center gap-1.5 rounded-md px-2 [--secondary:var(--section)]";
