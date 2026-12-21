import type { UpdateCaptainInput } from "@ton618/core";

/**
 * Keeps only the fields of an Edit Captain save that differ from what the form loaded, so a
 * save never sends back a value the person didn't change. A stale form can then never revert a
 * newer saved name, description or setting (TON-333).
 *
 * `baseline` is the same patch built from the form right after it hydrated from the stored
 * record; `next` is built at submit. Fields compare by value (objects as JSON).
 */
export function changedCaptainFields(
  baseline: UpdateCaptainInput | null,
  next: UpdateCaptainInput,
): UpdateCaptainInput {
  if (!baseline) return next;
  const changed: Record<string, unknown> = {};
  for (const [key, value] of Object.entries(next) as [keyof UpdateCaptainInput, unknown][]) {
    if (JSON.stringify(value ?? null) !== JSON.stringify(baseline[key] ?? null)) changed[key] = value;
  }
  return changed as UpdateCaptainInput;
}
