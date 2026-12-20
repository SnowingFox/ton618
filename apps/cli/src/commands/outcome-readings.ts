import type { Ton618ApiClient } from '@ton618/core/api';
import type { OutcomeReading } from '@ton618/core/protocol';
import { isJsonMode } from '../cli/ai-mode';
import { writeJson, writeLine } from '../cli/ai-output';
import { withApiHints } from '../cli/api-errors';
import { optString } from '../cli/args';
import { confirmDestructive } from '../cli/confirm';
import { matchByPrefix } from '../cli/resolve';
import { SilentError } from '../errors';
import type { GlobalCliOptions, TonCommandRuntime } from '../runtime';

export type OutcomeReadingsOptions = GlobalCliOptions & {
  range?: string;
  edit?: string;
  delete?: string;
  note?: string;
  yes?: boolean;
  y?: boolean;
};

export interface RunOutcomeReadingsArgs {
  client: Ton618ApiClient;
  runtime: TonCommandRuntime;
  options: OutcomeReadingsOptions;
  ref: string;
  valueArg: string | undefined;
  now: Date;
  formatValue: (v: number | null | undefined, unit?: string) => string;
  filterByRange: (readings: readonly OutcomeReading[], range: string, now: Date) => OutcomeReading[];
  parseValue: (raw: string | number | undefined, label: string) => number | undefined;
}

const hints = (ref: string) => ({
  feature: 'outcomes',
  noun: 'outcome',
  ref,
  listCommand: 'ton outcomes list',
});

export const runOutcomeReadings = async ({
  client,
  runtime,
  options,
  ref,
  valueArg,
  now,
  formatValue,
  filterByRange,
  parseValue,
}: RunOutcomeReadingsArgs): Promise<number> => {
  const editId = optString(options.edit);
  const delId = optString(options.delete);
  if (editId && delId) {
    throw new SilentError('Pass either --edit or --delete, not both.');
  }

  const detail = await withApiHints(hints(ref), () => client.getOutcome(ref));

  if (editId || delId) {
    const rawId = (editId ?? delId)!;
    const readingId = matchByPrefix(
      detail.readings.map((r) => ({
        id: r.id,
        label: `${formatValue(r.value, detail.outcome.unit)} @ ${r.measuredAt.slice(0, 16).replace('T', ' ')}`,
      })),
      rawId,
      { noun: 'reading', listCommand: `ton outcomes readings ${ref}` },
    );

    if (delId) {
      const shortId = readingId.slice(0, 8);
      await confirmDestructive(
        runtime,
        options,
        `Delete reading ${shortId} on ${detail.outcome.code}?`,
        `delete reading ${shortId} on ${detail.outcome.code}`,
      );
      await withApiHints(hints(ref), () =>
        client.editOutcomeReading(detail.outcome.id, readingId, { delete: true }),
      );
      if (isJsonMode(options)) {
        writeJson(runtime, { deleted: true, outcomeId: detail.outcome.id, readingId });
        return 0;
      }
      writeLine(runtime, `Deleted reading ${shortId}`);
      return 0;
    }

    const value = parseValue(valueArg, '<value>');
    await withApiHints(hints(ref), () =>
      client.editOutcomeReading(detail.outcome.id, readingId, {
        value,
        note: optString(options.note),
      }),
    );
    if (isJsonMode(options)) {
      writeJson(runtime, { edited: true, outcomeId: detail.outcome.id, readingId, value, note: optString(options.note) });
      return 0;
    }
    writeLine(runtime, `Edited reading ${readingId.slice(0, 8)}`);
    return 0;
  }

  const list = filterByRange(detail.readings, optString(options.range) ?? 'all', now);
  if (isJsonMode(options)) {
    writeJson(runtime, list);
    return 0;
  }
  if (list.length === 0) {
    writeLine(runtime, `No readings on ${ref} yet.`);
    return 0;
  }
  for (const r of list) {
    writeLine(
      runtime,
      `${r.id.slice(0, 8)}  ${r.measuredAt.slice(0, 16).replace('T', ' ')}  ${formatValue(r.value, detail.outcome.unit).padEnd(12)} ${r.note ?? ''}`,
    );
  }
  return 0;
};
