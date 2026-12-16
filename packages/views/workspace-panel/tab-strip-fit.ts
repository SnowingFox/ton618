/**
 * Whether the strip's last resident tab (Integrations) should show its icon instead of its label
 * (TON-176): only when the full label would clip at the strip's right edge and the icon makes the
 * resident tabs fit. When even the icon doesn't help (a phone), the label stays and the strip
 * scrolls with its edge fade. Pure, so the measurement never oscillates: `fullRight` is always the
 * right edge the tab would have with its full label, whichever form is on screen.
 */
export function compactLastResidentTab(input: {
  /** Right edge of the tab with its full label, in strip coordinates. */
  fullRight: number;
  /** Width the label takes beyond the icon (label width minus icon width). */
  labelExtra: number;
  /** Width the strip may use before the `+` button. */
  available: number;
}): boolean {
  const { fullRight, labelExtra, available } = input;
  if (!(available > 0) || !(labelExtra > 0)) return false;
  const tolerance = 0.5;
  return fullRight > available + tolerance && fullRight - labelExtra <= available + tolerance;
}
