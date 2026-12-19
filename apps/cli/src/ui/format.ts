import pc from 'picocolors';

const ANSI_RE = /\x1B\[[0-9;]*m/g;

export const stripAnsi = (value: string): string => value.replace(ANSI_RE, '');

/** Estimate terminal display width for a Unicode code point (CJK/fullwidth = 2). */
const charDisplayWidth = (codePoint: number): number => {
  if (
    (codePoint >= 0x1100 && codePoint <= 0x115f) ||
    codePoint === 0x2329 ||
    codePoint === 0x232a ||
    (codePoint >= 0x2e80 && codePoint <= 0x303e) ||
    (codePoint >= 0x3040 && codePoint <= 0xa4cf) ||
    (codePoint >= 0xac00 && codePoint <= 0xd7a3) ||
    (codePoint >= 0xf900 && codePoint <= 0xfaff) ||
    (codePoint >= 0xfe10 && codePoint <= 0xfe19) ||
    (codePoint >= 0xfe30 && codePoint <= 0xfe6f) ||
    (codePoint >= 0xff00 && codePoint <= 0xff60) ||
    (codePoint >= 0xffe0 && codePoint <= 0xffe6) ||
    (codePoint >= 0x1f300 && codePoint <= 0x1f9ff) ||
    (codePoint >= 0x20000 && codePoint <= 0x3fffd)
  ) {
    return 2;
  }
  return 1;
};

export const visibleLength = (value: string): number => {
  const plain = stripAnsi(value);
  let width = 0;
  for (const ch of plain) {
    const cp = ch.codePointAt(0);
    if (cp !== undefined) {
      width += charDisplayWidth(cp);
    }
  }
  return width;
};

export const padVisible = (value: string, width: number): string => {
  const len = visibleLength(value);
  return len >= width ? value : value + ' '.repeat(width - len);
};

export const shortId = (id: string, len = 8): string =>
  id.length <= len ? id : id.slice(0, len);

export const truncate = (value: string | undefined, maxWidth: number): string => {
  if (!value) return '';
  const collapsed = value.replace(/\s+/g, ' ').trim();
  if (visibleLength(collapsed) <= maxWidth) return collapsed;
  if (maxWidth <= 1) return collapsed.slice(0, maxWidth);

  let out = '';
  let width = 0;
  const budget = maxWidth - 1;
  for (const ch of collapsed) {
    const cp = ch.codePointAt(0);
    const w = cp !== undefined ? charDisplayWidth(cp) : 1;
    if (width + w > budget) break;
    out += ch;
    width += w;
  }
  return `${out.trimEnd()}…`;
};

export const formatCost = (usd: number | undefined): string => {
  if (usd === undefined || usd === null || Number.isNaN(usd)) return '$0.00';
  if (usd === 0) return '$0.00';
  if (usd < 0.01) return `$${usd.toFixed(4)}`;
  return `$${usd.toFixed(2)}`;
};

export const formatTokens = (count: number | undefined): string => {
  if (!count || Number.isNaN(count)) return '0';
  if (count >= 1_000_000) return `${(count / 1_000_000).toFixed(2)}M`;
  if (count >= 1_000) return `${(count / 1_000).toFixed(1)}k`;
  return String(Math.round(count));
};

export const formatDurationMs = (ms: number | undefined): string => {
  if (ms === undefined || ms === null || Number.isNaN(ms)) return '-';
  if (ms < 1000) return `${Math.round(ms)}ms`;
  const secs = ms / 1000;
  if (secs < 60) return `${secs.toFixed(1)}s`;
  const mins = Math.floor(secs / 60);
  const rem = Math.round(secs % 60);
  if (mins < 60) return `${mins}m${rem}s`;
  const hours = Math.floor(mins / 60);
  return `${hours}h${mins % 60}m`;
};

export const formatRelativeTime = (
  iso: string | undefined,
  now: Date = new Date()
): string => {
  if (!iso) return '-';
  const ts = Date.parse(iso);
  if (Number.isNaN(ts)) return iso;
  const diffSec = Math.round((now.getTime() - ts) / 1000);
  if (diffSec < 0) return 'just now';
  if (diffSec < 5) return 'now';
  if (diffSec < 60) return `${diffSec}s ago`;
  const diffMin = Math.floor(diffSec / 60);
  if (diffMin < 60) return `${diffMin}m ago`;
  const diffHr = Math.floor(diffMin / 60);
  if (diffHr < 24) return `${diffHr}h ago`;
  const diffDay = Math.floor(diffHr / 24);
  return `${diffDay}d ago`;
};

export const formatStatus = (status: string, colorize: boolean): string => {
  if (!colorize) return status;
  switch (status) {
    case 'running':
    case 'online':
    case 'ok':
    case 'completed':
    case 'approved':
    case 'approved_for_session':
    case 'done':
    case 'open':
    case 'passing':
      return pc.green(status);
    case 'in_progress':
      return pc.cyan(status);
    case 'awaiting_approval':
    case 'awaiting_question':
    case 'awaiting_plan':
    case 'waiting':
    case 'pending':
    case 'proposed':
    case 'probing':
    case 'degraded':
    case 'in_review':
      return pc.yellow(status);
    case 'merged':
      return pc.magenta(status);
    case 'error':
    case 'failed':
    case 'failing':
    case 'offline':
    case 'denied':
    case 'stopped':
    case 'cancelled':
    case 'closed':
      return pc.red(status);
    case 'idle':
    case 'archived':
    case 'unknown':
    case 'todo':
    case 'draft':
    default:
      return pc.dim(status);
  }
};

export const renderTable = (
  headers: string[],
  rows: string[][],
  colorize: boolean
): string => {
  const widths = headers.map((h, col) =>
    Math.max(
      visibleLength(h),
      ...rows.map((row) => visibleLength(row[col] ?? ''))
    )
  );

  const lines: string[] = [];
  const headerLine = headers
    .map((h, i) => {
      const padded = padVisible(h, widths[i]!);
      return colorize ? pc.bold(pc.dim(padded)) : padded;
    })
    .join('  ');
  lines.push(headerLine);

  for (const row of rows) {
    const rendered = headers
      .map((_, i) => padVisible(row[i] ?? '', widths[i]!))
      .join('  ')
      .trimEnd();
    lines.push(rendered);
  }

  return lines.join('\n');
};

/**
 * Format integer micro-USD (`*Micros`) as dollars: `$1.23`, `$1,234.50`, `-$0.12`.
 * Sub-cent amounts keep four decimals (`$0.0042`). Integer math, no float rounding drift.
 */
export const formatMicros = (micros: number | undefined | null): string => {
  if (micros === undefined || micros === null || !Number.isFinite(micros)) {
    return '$0.00';
  }
  const sign = micros < 0 ? '-' : '';
  const abs = Math.abs(Math.round(micros));
  if (abs === 0) return '$0.00';
  if (abs < 10_000) {
    const tenThousandths = Math.round(abs / 100);
    return `${sign}$0.${String(tenThousandths).padStart(4, '0')}`;
  }
  const cents = Math.round(abs / 10_000);
  const dollars = Math.floor(cents / 100);
  return `${sign}$${dollars.toLocaleString('en-US')}.${String(cents % 100).padStart(2, '0')}`;
};

/**
 * Seconds-inclusive duration (`59s`, `1m 0s`, `1h 0m 5s`, `2d 3h 4m 5s`), floored,
 * never below `1s`. Mirrors `formatDuration` in @galaxia/ui so CLI and app agree.
 */
export const formatDuration = (ms: number): string => {
  const total = Number.isFinite(ms) ? Math.max(1, Math.floor(ms / 1000)) : 1;
  const days = Math.floor(total / 86_400);
  const hours = Math.floor((total % 86_400) / 3600);
  const mins = Math.floor((total % 3600) / 60);
  const secs = total % 60;
  if (days > 0) return `${days}d ${hours}h ${mins}m ${secs}s`;
  if (hours > 0) return `${hours}h ${mins}m ${secs}s`;
  if (mins > 0) return `${mins}m ${secs}s`;
  return `${secs}s`;
};

/** Latency-style milliseconds: `350ms`, `1.5s`, then {@link formatDuration} past a minute. */
export const formatLatencyMs = (ms: number | undefined | null): string => {
  if (ms === undefined || ms === null || !Number.isFinite(ms)) return '-';
  if (ms < 1000) return `${Math.round(ms)}ms`;
  if (ms < 60_000) return `${(ms / 1000).toFixed(1)}s`;
  return formatDuration(ms);
};

/** Binary byte sizes: `512 B`, `1.5 KB`, `3.2 GB`. */
export const formatBytes = (bytes: number | undefined | null): string => {
  if (bytes === undefined || bytes === null || !Number.isFinite(bytes)) return '-';
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  let value = Math.max(0, bytes);
  let unit = 0;
  while (value >= 1024 && unit < units.length - 1) {
    value /= 1024;
    unit += 1;
  }
  return unit === 0 ? `${Math.round(value)} B` : `${value.toFixed(1)} ${units[unit]}`;
};

/** Thousands-grouped integer (`1,234`). */
export const formatCount = (value: number | undefined | null): string =>
  value === undefined || value === null || !Number.isFinite(value)
    ? '0'
    : Math.round(value).toLocaleString('en-US');

/** A 0..1 ratio (or an already-scaled 0..100 value) as `91.7%`. */
export const formatPercent = (value: number | undefined | null): string => {
  if (value === undefined || value === null || !Number.isFinite(value)) return '-';
  const pct = Math.abs(value) <= 1 ? value * 100 : value;
  return `${pct.toFixed(1)}%`;
};

/**
 * A future timestamp as `in 3h 59m 0s` (seconds-inclusive); past ones fall back to
 * {@link formatRelativeTime} (`5m ago`).
 */
export const formatUntil = (iso: string | undefined, now: Date = new Date()): string => {
  if (!iso) return '-';
  const ts = Date.parse(iso);
  if (Number.isNaN(ts)) return iso;
  const diffMs = ts - now.getTime();
  if (diffMs <= 0) return formatRelativeTime(iso, now);
  return `in ${formatDuration(diffMs)}`;
};
