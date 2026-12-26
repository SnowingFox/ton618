import { formatDay } from "./usage-model";

export interface DayValue {
  /** YYYY-MM-DD */
  day: string;
  value: number;
}

export interface UsageColumn {
  key: string;
  /** "Dec 3", or "Dec 3 – Dec 9" for a column of several days. */
  label: string;
  value: number;
  /** The days it stands for, as places in the list. */
  from: number;
  to: number;
}

/** One column a day, and several days in one where there are more than `most`. The last column ends with the last day. */
export function usageColumns(days: readonly DayValue[], most: number): UsageColumn[] {
  const size = Math.max(1, Math.ceil(days.length / most));
  const out: UsageColumn[] = [];
  for (let end = days.length; end > 0; end -= size) {
    const from = Math.max(0, end - size), part = days.slice(from, end);
    const first = formatDay(part[0]!.day), last = formatDay(part.at(-1)!.day);
    out.unshift({ key: part[0]!.day, label: first === last ? first : `${first} – ${last}`, value: part.reduce((sum, d) => sum + d.value, 0), from, to: end });
  }
  return out;
}
