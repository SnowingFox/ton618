/**
 * Turns this tab's person started, by turn id: noted only when the server answers a send made here
 * with the turn it created. An ordinary thread's turns carry no sender, so this is the one sure
 * sign of "my turn". Kept in memory only: after a reload no turn counts.
 */
const ownTurns = new Set<string>();
/** Only the newest turn of a thread is ever looked up; oldest dropped first. */
const MAX_OWN_TURNS = 200;

export function noteOwnTurn(turnId: string | undefined): void {
  if (!turnId) return;
  ownTurns.add(turnId);
  if (ownTurns.size > MAX_OWN_TURNS) ownTurns.delete(ownTurns.values().next().value!);
}

export function isOwnTurn(turnId: string): boolean {
  return ownTurns.has(turnId);
}
