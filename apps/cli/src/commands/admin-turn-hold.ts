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
    ? `on, ends ${formatUntil(hold.heldUntil, now)} (${hold.heldUntil})`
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
      hold.runningTurns === 0
        ? 'No turn is running: you can install the update. Then run `ton admin resume`.'
        : 'Wait until no turn runs before you install the update.'
    );
  } else if (hold.waitingMessages > 0) {
    lines.push('The waiting ones start a few at a time.');
  }
  return lines.join('\n');
};

/** `ton admin hold [--minutes N] | resume | status` (server operator only). */
export const runTurnHoldCommand = async (
  command: TurnHoldCommand,
  options: GlobalCliOptions & { minutes?: number | string },
  runtime: TonCommandRuntime
): Promise<number> => {
  const { turnHold } = runtime.createClient(options);
  const hold =
    command === 'hold'
      ? await turnHold.hold(optInt(options.minutes, '--minutes', 1, MAX_MINUTES) ?? DEFAULT_MINUTES)
      : command === 'resume'
        ? await turnHold.resume()
        : await turnHold.status();
  if (isJsonMode(options)) writeJson(runtime, hold);
  else writeLine(runtime, formatTurnHoldText(hold, runtime.now()));
  return 0;
};
