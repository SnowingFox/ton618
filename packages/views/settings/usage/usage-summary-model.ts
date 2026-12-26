export function localTimeZone(): string | undefined {
  try {
    return Intl.DateTimeFormat().resolvedOptions().timeZone || undefined;
  } catch {
    return undefined;
  }
}

/** Micro-USD for big numbers: `$16.16`, `$1,234`, `$0` (never "<$0.01" noise on the cards). */
export function formatMicrosCompact(micros: number | undefined): string {
  const m = Math.max(0, Math.round(micros ?? 0));
  if (m === 0) return "$0";
  const usd = m / 1_000_000;
  if (usd < 0.01) return "<$0.01";
  if (usd < 1000) return `$${usd.toFixed(2)}`;
  return `$${Math.round(usd).toLocaleString("en-US")}`;
}

/** What models cost: `$412.60`. */
export const formatCost = (usd: number | undefined): string => formatMicrosCompact((usd ?? 0) * 1e6);

/** What is left of something: `$3.84` / `$20` / `29,328`. */
export function formatAllowance(value: number, unit: "micros" | "minutes"): string {
  if (unit === "minutes") return Math.max(0, Math.round(value)).toLocaleString("en-US");
  const m = Math.max(0, Math.round(value));
  if (m > 0 && m < 10_000) return "<$0.01";
  if (m % 1_000_000 === 0) return `$${(m / 1_000_000).toLocaleString("en-US")}`;
  return `$${(m / 1_000_000).toLocaleString("en-US", { minimumFractionDigits: 2, maximumFractionDigits: 2 })}`;
}
