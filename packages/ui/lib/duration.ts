/**
 * The one duration formatter for the app. Live timers must not change width at
 * unit boundaries, so once a higher unit is present every lower unit is shown,
 * including zeros, and seconds are kept at every magnitude:
 *   < 60s  -> "59s"
 *   < 1h   -> "1m 0s", "10m 8s"
 *   < 1d   -> "1h 0m 0s", "1h 10m 5s"
 *   >= 1d  -> "1d 0h 0m 0s", "2d 3h 4m 5s"
 * Every unit is floored (never rounded up into "60s"), with no decimal seconds.
 * Anything under one second reads "1s" so a finished step never says "0s".
 */

export type DurationUnit = "d" | "h" | "m" | "s"

export interface DurationPart {
  value: number
  unit: DurationUnit
}

const SECS_PER_MIN = 60
const SECS_PER_HOUR = 3600
const SECS_PER_DAY = 86_400

export function splitDuration(ms: number): DurationPart[] {
  const total = Number.isFinite(ms) ? Math.max(1, Math.floor(ms / 1000)) : 1
  const days = Math.floor(total / SECS_PER_DAY)
  const hours = Math.floor((total % SECS_PER_DAY) / SECS_PER_HOUR)
  const mins = Math.floor((total % SECS_PER_HOUR) / SECS_PER_MIN)
  const secs = total % SECS_PER_MIN
  if (days > 0) {
    return [
      { value: days, unit: "d" },
      { value: hours, unit: "h" },
      { value: mins, unit: "m" },
      { value: secs, unit: "s" },
    ]
  }
  if (hours > 0) {
    return [
      { value: hours, unit: "h" },
      { value: mins, unit: "m" },
      { value: secs, unit: "s" },
    ]
  }
  if (mins > 0) {
    return [
      { value: mins, unit: "m" },
      { value: secs, unit: "s" },
    ]
  }
  return [{ value: secs, unit: "s" }]
}

export function formatDuration(ms: number): string {
  return splitDuration(ms)
    .map((part) => `${part.value}${part.unit}`)
    .join(" ")
}

/**
 * Min width (in `ch`) for a live duration slot so a ticking timer never nudges
 * its neighbours: each segment reserves two digits plus its unit, with spaces.
 */
export function durationSlotWidthCh(ms: number): number {
  const parts = splitDuration(ms).length
  return parts * 3 + (parts - 1)
}
