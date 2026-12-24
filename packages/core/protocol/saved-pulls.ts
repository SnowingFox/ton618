/**
 * Where the work of an ended sandbox is when no branch has it any more, as after a squash merge (TON-469):
 * "kept on GitHub in pull request #7". "" without a number: `pulls` can come from an event's untyped data.
 */
export function keptInPulls(pulls: unknown): string {
  const numbers = Array.isArray(pulls) ? pulls.filter((n): n is number => Number.isInteger(n) && n > 0) : [];
  const names = [...new Set(numbers)].map((n) => `#${n}`);
  if (names.length === 0) return "";
  const list = names.length === 1 ? names[0] : `${names.slice(0, -1).join(", ")} and ${names.at(-1)}`;
  return `kept on GitHub in pull request${names.length === 1 ? "" : "s"} ${list}`;
}
