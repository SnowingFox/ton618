/**
 * Turns sent from this tab, by turn id, with the person who sent them. Noted only when the server
 * answers a send made here with the turn it created: an ordinary thread's turns carry no sender, so
 * this is the one sure sign of "my turn". Kept in memory only, so after a reload no turn counts.
 */
const ownTurns = new Map<string, string>();
/** Only the newest turn of a thread is ever looked up; oldest dropped first. */
const MAX_OWN_TURNS = 200;

/** `userId`: who was signed in when the message was sent, not when the reply arrived. */
export function noteOwnTurn(turnId: string | undefined, userId: string | undefined): void {
  if (!turnId || !userId) return;
  ownTurns.set(turnId, userId);
  if (ownTurns.size > MAX_OWN_TURNS) ownTurns.delete(ownTurns.keys().next().value!);
}

export function isOwnTurn(turnId: string, userId: string): boolean {
  return ownTurns.get(turnId) === userId;
}

/** This turn no longer counts, for good. */
export function forgetOwnTurn(turnId: string): void {
  ownTurns.delete(turnId);
}

/** Another person signs in, or this one signs out. */
export function forgetAllOwnTurns(): void {
  ownTurns.clear();
}
