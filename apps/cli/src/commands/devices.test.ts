import { describe, expect, test } from 'bun:test';
import { INSTALL_COMMAND, formatPairCommand, formatSetupKeyText } from './devices';

describe('ton devices setup-key', () => {
  test('prints the install line and a single-use pair command', () => {
    const command = formatPairCommand('https://ton618.ai-skills.sh/', ' ton_dk_abc ');
    expect(command).toBe('ton618-daemon pair --server https://ton618.ai-skills.sh --key ton_dk_abc');
    expect(formatPairCommand('https://x.dev', 'ton_dk_abc', true).endsWith(' --pool')).toBe(true);
    const text = formatSetupKeyText(
      command,
      '2026-12-15T10:15:00Z',
      false,
      new Date('2026-12-15T10:00:00Z')
    );
    expect(text).toContain(INSTALL_COMMAND);
    expect(text).toContain(command);
    expect(text).toContain('Single use');
  });
});
