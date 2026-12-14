import { describe, expect, test } from 'bun:test';
import { formatCheckoutStatusLine } from './show';

describe('formatCheckoutStatusLine', () => {
  test('phases', () => {
    expect(formatCheckoutStatusLine(undefined)).toBeNull();
    expect(formatCheckoutStatusLine({ phase: 'ready', path: '/x' })).toBeNull();
    expect(formatCheckoutStatusLine({ phase: 'cloning', repo: 'acme/web', percent: 41.6, step: 'Receiving objects' })).toBe(
      'cloning acme/web 42% (Receiving objects)'
    );
    expect(formatCheckoutStatusLine({ phase: 'preparing', repo: 'acme/web', step: 'Creating worktree' })).toBe(
      'preparing acme/web (Creating worktree)'
    );
    expect(formatCheckoutStatusLine({ phase: 'error', error: "Couldn't clone acme/web: permission denied", fix: 'connect_github' })).toBe(
      "Couldn't clone acme/web: permission denied  fix=connect_github"
    );
  });
});
