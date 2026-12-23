import type { Outcome, OutcomeReading } from "@ton618/core";
import { formatMetricNumber, formatMetricValue, formatUsd, isCountUnit } from "../outcomes/outcome-model";

export function planProgress(tasks: readonly Outcome["tasks"][number][]): { done: number; total: number; needsYou: number } | null {
  if (tasks.length === 0) return null;
  let done = 0;
  let needsYou = 0;
  for (const t of tasks) {
    if (t.status === "done" || t.status === "cancelled") done++;
    if (t.status === "needs_you") needsYou++;
  }
  return { done, total: tasks.length, needsYou };
}

/** Use measured time, never synthesize a baseline or append a summary as a reading. */
export function overviewTrend(readings: readonly OutcomeReading[], target?: number | null) {
  const samples = readings
    .map((reading) => ({ ...reading, time: Date.parse(reading.measuredAt) }))
    .filter((row) => Number.isFinite(row.value) && Number.isFinite(row.time))
    .sort((a, b) => a.time - b.time);
  if (!samples.length) return null;
  const goal = target != null && Number.isFinite(target) ? target : null;
  const values = samples.map((row) => row.value);
  if (goal != null) values.push(goal);
  const low = Math.min(...values);
  const high = Math.max(...values);
  const y = (value: number) => high === low ? 10 : 17 - 14 * ((value - low) / (high - low));
  const start = samples[0]!.time;
  const span = samples[samples.length - 1]!.time - start;
  const points = samples.map((row) => ({
    ...row,
    x: span ? 2 + 59 * ((row.time - start) / span) : 61,
    y: y(row.value),
  }));
  return { points, targetY: goal == null ? null : y(goal) };
}

export function overviewMetric({ current, target, unit }: Pick<Outcome, "current" | "target" | "unit">) {
  const suffix = unit?.trim();
  const format = (value: number) => suffix && isCountUnit(suffix) && suffix !== "count"
    ? `${formatMetricNumber(value)} ${suffix}`
    : formatMetricValue(value, suffix);
  if (current == null || !Number.isFinite(current)) {
    return target != null && Number.isFinite(target) ? `No readings · Target ${format(target)}` : "No readings yet";
  }
  if (target == null || !Number.isFinite(target)) return format(current);
  const money = suffix === "$" || suffix?.toLowerCase() === "usd";
  return `${money ? format(current) : formatMetricNumber(current)} of ${format(target)}`;
}

export function approvedBudget({ approved, totalUsd, spentUsd, recurringPeriod, recurringUsd }: Outcome["budget"]) {
  if (!approved || !Number.isFinite(totalUsd) || totalUsd <= 0 || !Number.isFinite(spentUsd) || spentUsd < 0) return null;
  const refill = recurringUsd && recurringUsd > 0 && recurringPeriod
    ? `${formatUsd(recurringUsd, { cents: !Number.isInteger(recurringUsd) })} ${recurringPeriod}` : "No refill";
  const spend = `${formatUsd(spentUsd, { cents: true })} of ${formatUsd(totalUsd, { cents: !Number.isInteger(totalUsd) })}`;
  return { spend, refill, fraction: Math.min(spentUsd / totalUsd, 1) };
}
