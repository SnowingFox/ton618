import type { TurnHold } from '@ton618/core/protocol';
import { isJsonMode } from '../cli/ai-mode';
import { writeJson, writeLine } from '../cli/ai-output';
import { optInt } from '../cli/args';
import type { GlobalCliOptions, TonCommandRuntime } from '../runtime';
import { formatUntil } from '../ui/format';

export const TURN_HOLD_COMMANDS = ['hold', 'resume', 'status'] as const;
export type TurnHoldCommand = (typeof TURN_HOLD_COMMANDS)[number];

const DEFAULT_MINUTES = 15;
const MAX_MINUTES = 60;

const plural = (n: number, one: string): string => `${n} ${one}${n === 1 ? '' : 's'}`;

export const formatTurnHoldText = (hold: TurnHold, now: Date): string => {
  const state = hold.active
    ? `on, ends ${formatUntil(hold.heldUntil, now)} (${hold.heldUntil}), by ${hold.startedBy || 'somebody'}${hold.reason ? `: ${hold.reason}` : ''}`
    : hold.endedReason === 'expired'
      ? `off (the last one ended by itself, ${formatUntil(hold.endedAt, now)})`
      : 'off';
  const running =
    plural(hold.runningTurns, 'turn') + (hold.awaitingPerson > 0 ? `, ${hold.awaitingPerson} wait for a person` : '');
  const lines = [
    `Hold on new turns: ${state}`,
    `  still running:   ${running}`,
    `  waiting:         ${plural(hold.waitingMessages, 'message')} in ${plural(hold.waitingThreads, 'thread')}`,
  ];
  if (hold.active) {
    lines.push(
      hold.ready
        ? 'No turn is running: you can install the update. Then run `ton admin resume`.'
        : hold.unsavedUpdates
          ? `${plural(hold.unsavedUpdates, 'crew update')} not saved yet. Wait before you install the update.`
          : hold.runningTurns > 0
          ? 'Wait until no turn runs before you install the update.'
          : 'A sandbox is starting. Wait for it before you install the update.'
    );
  } else if (hold.waitingMessages > 0) {
    lines.push('The waiting ones start a few at a time.');
  }
  return lines.join('\n');
};

/** `ton admin hold [--minutes N] [--change-end] | resume | status` (server operator only). */
export const runTurnHoldCommand = async (
  command: TurnHoldCommand,
  options: GlobalCliOptions & { minutes?: number | string; changeEnd?: boolean },
  runtime: TonCommandRuntime
): Promise<number> => {
  const { turnHold } = runtime.createClient(options);
  let hold: TurnHold;
  let note = '';
  if (command === 'hold') {
    const minutes = optInt(options.minutes, '--minutes', 1, MAX_MINUTES) ?? DEFAULT_MINUTES;
    const before = await turnHold.status();
    hold = await turnHold.hold(minutes, options.changeEnd === true);
    if (before.active && !options.changeEnd) note = 'A hold was already on, so nothing changed. Add --change-end to move its end.';
  } else {
    hold = command === 'resume' ? await turnHold.resume() : await turnHold.status();
  }
  if (isJsonMode(options)) writeJson(runtime, hold);
  else writeLine(runtime, [note, formatTurnHoldText(hold, runtime.now())].filter(Boolean).join('\n'));
  return 0;
};
