/*
 * The hero app mock's story, as a pure function of one clock `t` (ms into the
 * loop). Components never keep their own animation state: they ask these
 * helpers what is on screen at `t`, so the reduced-motion frame, the paused
 * frame and every recorded beat are just a different `t`.
 */

/** Design size of the full window. Desktop renders it 1:1; narrower screens scale it. */
export const DESIGN_W = 1136
export const DESIGN_H = 700

export const REQUEST =
  "Users say the sign-up form wipes everything when the email is taken. Fix it and add tests."

const TYPE_START = 900
const CHAR_MS = 38
const TYPE_END = TYPE_START + REQUEST.length * CHAR_MS

export const T = {
  typeStart: TYPE_START,
  typeEnd: TYPE_END,
  send: TYPE_END + 450,
  reply: TYPE_END + 1950,
  fanout: TYPE_END + 2900,
  askAt: 11200,
  answerAt: 11900,
  allDone: 14900,
  final: 15700,
  card: 15900,
  cursorIn: 17300,
  press: 18200,
  land: [18800, 19800, 20800] as const,
  landed: 21300,
  fadeOut: 26000,
  loop: 26500,
} as const

/** The frame shown with prefers-reduced-motion: everything delivered. */
export const FINAL_T = 22500

export function typedChars(t: number): number {
  if (t < T.typeStart) return 0
  if (t >= T.send) return 0
  return Math.min(REQUEST.length, Math.floor((t - T.typeStart) / CHAR_MS))
}

export type Harness = "claude" | "codex"

export interface Crew {
  thread: string
  issue: string
  title: string
  harness: Harness
  spawn: number
  steps: ReadonlyArray<readonly [number, string]>
  done: number
  handback: string
}

export const CREW: readonly Crew[] = [
  {
    thread: "TH-41",
    issue: "TON-129",
    title: "Keep form state on a taken email",
    harness: "claude",
    spawn: T.fanout,
    steps: [
      [T.fanout, "Reading api/signup.go"],
      [T.fanout + 1500, "Returning a field error"],
      [T.fanout + 3300, "go test ./api"],
    ],
    done: 12700,
    handback: "returns a field error and keeps the payload.",
  },
  {
    thread: "TH-42",
    issue: "TON-130",
    title: "Preserve inputs in SignUpForm",
    harness: "claude",
    spawn: T.fanout + 90,
    steps: [
      [T.fanout + 90, "Reading SignUpForm.tsx"],
      [T.fanout + 1900, "Keeping values on error"],
      [12000, "pnpm vitest signup"],
    ],
    done: 13900,
    handback: "inputs survive the error now.",
  },
  {
    thread: "TH-43",
    issue: "TON-131",
    title: "Test the duplicate-email path",
    harness: "codex",
    spawn: T.fanout + 180,
    steps: [
      [T.fanout + 180, "Writing signup.e2e.ts"],
      [T.fanout + 2000, "Running on main"],
    ],
    done: 10400,
    handback: "the new test fails on main, as it should.",
  },
  {
    thread: "TH-44",
    issue: "TON-132",
    title: "Check the other forms",
    harness: "claude",
    spawn: T.fanout + 270,
    steps: [
      [T.fanout + 270, "Scanning 6 forms"],
      [T.fanout + 2300, "Profile, invite, billing"],
    ],
    done: 11500,
    handback: "the other 5 forms already keep their state.",
  },
]

export type CrewStatus = "hidden" | "running" | "asking" | "done"

export function crewStatus(c: Crew, t: number): CrewStatus {
  if (t < c.spawn) return "hidden"
  if (t >= c.done) return "done"
  if (c.thread === "TH-42" && t >= T.askAt && t < T.answerAt) return "asking"
  return "running"
}

/** TH-42 waits for the captain's answer. */
export const askingAt = (t: number) => t >= T.askAt && t < T.answerAt
/** How many questions wait for you: the crew's, then whether to merge. */
export const needsAt = (t: number) => (askingAt(t) ? 1 : 0) + (t >= T.card && t < T.landed ? 1 : 0)

export function crewStep(c: Crew, t: number): { index: number; label: string } {
  let index = 0
  c.steps.forEach(([at], i) => {
    if (t >= at) index = i
  })
  return { index, label: c.steps[index]![1] }
}

export interface Layer {
  n: number
  pr: number
  title: string
  head: string
  base: string
  add: number
  del: number
  open: number
}

export const STACK: readonly Layer[] = [
  { n: 1, pr: 355, title: "api: keep form state", head: "fix/signup-api", base: "main", add: 42, del: 8, open: 12900 },
  { n: 2, pr: 356, title: "web: preserve inputs", head: "fix/signup-web", base: "fix/signup-api", add: 17, del: 35, open: 14100 },
  { n: 3, pr: 357, title: "test: duplicate email", head: "fix/signup-test", base: "fix/signup-web", add: 64, del: 0, open: 14600 },
]

export type LayerStatus = "hidden" | "open" | "merged"

export function layerStatus(l: Layer, t: number): LayerStatus {
  if (t < l.open) return "hidden"
  if (t >= T.land[l.n - 1]!) return "merged"
  return "open"
}

/**
 * The base a layer shows: always its stacked parent (fix/signup-api, fix/signup-web), like a
 * stack panel that lists each layer against the layer below it. The restack moment is shown by
 * the "restacked" chip (layerRestacking), not by switching the base to main.
 */
export function layerBase(l: Layer, _t: number): string {
  return l.base
}

/** True for the short window right after a layer was restacked. */
export function layerRestacking(l: Layer, t: number): boolean {
  if (l.n === 1) return false
  const at = T.land[l.n - 2]!
  return t >= at && t < at + 1300 && t < T.land[l.n - 1]!
}

const easeOut = (x: number) => 1 - Math.pow(1 - x, 3)

/** Counts that roll up from 0 over `dur` once `start` has passed. */
export function countUp(target: number, start: number, t: number, dur = 800): number {
  if (t < start) return 0
  const p = Math.min(1, (t - start) / dur)
  return Math.round(target * easeOut(p))
}

/** Piecewise-linear token and cost meter for the captain header. */
const METER: ReadonlyArray<readonly [number, number]> = [
  [0, 12_400],
  [T.send, 12_400],
  [T.reply, 31_800],
  [T.allDone, 168_300],
  [T.final, 174_900],
  [T.landed, 181_200],
]

export function tokensAt(t: number): number {
  for (let i = 1; i < METER.length; i++) {
    const [t1, v1] = METER[i]!
    const [t0, v0] = METER[i - 1]!
    if (t <= t1) return Math.round(v0 + ((v1 - v0) * (t - t0)) / (t1 - t0))
  }
  return METER[METER.length - 1]![1]
}

export function formatTokens(n: number): string {
  return `${(n / 1000).toFixed(1)}k`
}

export function formatCost(tokens: number): string {
  return `$${(tokens * 0.0000046).toFixed(2)}`
}

/** The story runs about 9x faster than a real crew; times on screen use story time. */
const STORY_SPEED = 9

/** How long a crew thread has been running, always with seconds (`48s`, `1m 3s`). */
export function elapsed(from: number, t: number): string {
  const s = Math.max(0, Math.floor(((t - from) * STORY_SPEED) / 1000))
  return s < 60 ? `${s}s` : `${Math.floor(s / 60)}m ${s % 60}s`
}
