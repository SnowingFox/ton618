const BUSY = new Set(["plan_needs_idle", "turn_already_active", "turn_owner_only"]);

/** What to tell the person when a `/plan` send was refused (it is back in the composer, H2). */
export function planRefusedMessage(err: unknown): string {
  const code = err && typeof err === "object" ? (err as { code?: unknown }).code : undefined;
  if (typeof code === "string" && BUSY.has(code)) {
    return "Plan mode starts with a new turn. Send /plan once the thread is idle.";
  }
  return err instanceof Error ? err.message : "Couldn't start the plan.";
}
