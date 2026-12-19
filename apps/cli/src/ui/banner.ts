/**
 * ASCII banner for the Galaxia (`galaxia`) CLI.
 *
 * Uses a row-by-row 256-color grayscale ramp (mirroring ai-pkgs) so the
 * ANSI-shadow block art reads cleanly on both dark and light terminal themes.
 */

export const BANNER_LINES: readonly string[] = Object.freeze([
  '████████╗ ██████╗ ███╗   ██╗     ██████╗  ██╗ █████╗ ',
  '╚══██╔══╝██╔═══██╗████╗  ██║    ██╔════╝ ███║██╔══██╗',
  '   ██║   ██║   ██║██╔██╗ ██║    ███████╗ ╚██║╚█████╔╝',
  '   ██║   ██║   ██║██║╚██╗██║    ██╔═══██╗ ██║██╔══██╗',
  '   ██║   ╚██████╔╝██║ ╚████║    ╚██████╔╝ ██║╚█████╔╝',
  '   ╚═╝    ╚═════╝ ╚═╝  ╚═══╝     ╚═════╝  ╚═╝ ╚════╝ ',
]);

export const GRAYS: readonly string[] = Object.freeze([
  '\x1B[38;5;250m',
  '\x1B[38;5;248m',
  '\x1B[38;5;245m',
  '\x1B[38;5;243m',
  '\x1B[38;5;240m',
  '\x1B[38;5;238m',
]);

const RESET = '\x1B[0m';

export function gray(index: number): string {
  return GRAYS[index] ?? '';
}

export function renderBannerLines(): string[] {
  return BANNER_LINES.map((line, index) => {
    const prefix = gray(index);
    const suffix = prefix === '' ? '' : RESET;
    return `${prefix}${line}${suffix}`;
  });
}

export function renderLogo(): string {
  return renderBannerLines().join('\n');
}
