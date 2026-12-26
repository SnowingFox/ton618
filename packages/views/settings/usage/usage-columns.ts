import { formatDay, parseLocalISODate } from "./usage-model";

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

interface Counted {
  from?: string;
  to?: string;
}

/** Inside of what was counted: the first and the last day of a range are often not whole. */
const inside = (from: Date, to: Date, { from: first, to: last }: Counted) => ({
  from: first && Date.parse(first) > from.getTime() ? first : from.toISOString(),
  to: last && Date.parse(last) < to.getTime() ? last : to.toISOString(),
});

/** From the first of these days up to the midnight after the last one. Turns are counted by days in UTC. */
export const utcDays = (first: string, last: string, counted: Counted) => inside(new Date(`${first}T00:00:00.000Z`), new Date(Date.parse(`${last}T00:00:00.000Z`) + 86_400_000), counted);

/** The same for sandboxes, which are counted by the days of the reader. */
export function localDays(first: string, last: string, counted: Counted) {
  const from = parseLocalISODate(first)!, to = parseLocalISODate(last)!;
  return inside(from, new Date(to.getFullYear(), to.getMonth(), to.getDate() + 1), counted);
}
