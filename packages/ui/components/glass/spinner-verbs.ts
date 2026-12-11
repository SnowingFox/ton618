/**
 * Calm activity verbs for live "thinking" lines, curated to plain words only —
 * no whimsical vocabulary. Deterministic FNV-1a hashing keeps a turn/task on a
 * stable verb across renders, and `rotateSpinnerVerb` advances it slowly over time.
 */

export const DEFAULT_PLANNING_VERB = "Planning next moves"

export const PLANNING_VERBS = [
  "Planning next moves",
  "Reasoning",
  "Considering",
  "Analyzing",
  "Reflecting",
  "Weighing options",
  "Working it out",
  "Connecting the dots",
] as const

/** Single-word verbs that read naturally as "<Verb> for 12s". */
export const THINKING_VERBS = [
  "Thinking",
  "Reasoning",
  "Considering",
  "Analyzing",
  "Reflecting",
  "Planning",
  "Evaluating",
  "Pondering",
] as const

export const TURN_COMPLETION_VERBS = ["Worked"] as const

/** How long one rotating verb stays on screen before the next one rolls in. */
export const SPINNER_VERB_ROTATE_MS = 6000

function hashSeed(seed: string): number {
  let hash = 0x811c9dc5
  for (let i = 0; i < seed.length; i += 1) {
    hash ^= seed.charCodeAt(i)
    hash = Math.imul(hash, 0x01000193)
  }
  return hash >>> 0
}

/**
 * Deterministically pick a verb from `verbs` (defaults to `PLANNING_VERBS`)
 * for a given turn, task, or session seed.
 */
export function pickSpinnerVerb(
  seed: string,
  verbs: readonly string[] = PLANNING_VERBS
): string {
  if (verbs.length === 0) return DEFAULT_PLANNING_VERB
  const trimmed = seed.trim()
  if (!trimmed) return verbs[0] ?? DEFAULT_PLANNING_VERB
  return verbs[hashSeed(trimmed) % verbs.length] ?? DEFAULT_PLANNING_VERB
}

/**
 * Rotating verb for a live thinking line. The first verb is always "Thinking"
 * so the line opens with the plainest word; later ticks walk the list from a
 * seed-dependent offset so parallel turns don't rotate in lockstep.
 */
export function rotateSpinnerVerb(
  seed: string,
  tick: number,
  verbs: readonly string[] = THINKING_VERBS
): string {
  if (verbs.length === 0) return "Thinking"
  const safeTick = Number.isFinite(tick) && tick > 0 ? Math.floor(tick) : 0
  if (safeTick === 0) return verbs[0] ?? "Thinking"
  const offset = hashSeed(seed.trim() || "seed") % verbs.length
  return verbs[(offset + safeTick) % verbs.length] ?? "Thinking"
}
