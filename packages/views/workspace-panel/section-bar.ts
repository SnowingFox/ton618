/**
 * The light grey fill of every Overview section header bar (Flows, Needs you, In progress, Threads,
 * Pull requests, Drive, Memory, Integrations, Outcomes, Subagents, Stack) and of its loading
 * placeholder. One value, so the bars can't drift apart (TON-357).
 */
export const SECTION_BAR = "bg-secondary";

/** The fill of a bar that is itself a button. */
export const SECTION_BAR_INTERACTIVE = "bg-secondary hover:bg-secondary-hover";

/** Scope the lighter section tint and compact disclosures to Overview, including its placeholder. */
export const OVERVIEW_LAYOUT = "ton-overview flex min-w-0 flex-col gap-1 p-2";
export const OVERVIEW_BAR = "flex h-7 shrink-0 items-center gap-1.5 rounded-md px-2 [--secondary:var(--section)]";
