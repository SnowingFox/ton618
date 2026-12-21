"use client"

import * as React from "react"
import { cn } from "../../lib/utils"

export interface NumberRollProps {
  /** Numeric value to display. */
  value: number
  /** Optional prefix (e.g. "+" or "-"). */
  prefix?: string
  /** Optional suffix (e.g. "%"). */
  suffix?: string
  /** Optional locale formatter; defaults to plain integer string. */
  format?: (value: number) => string
  className?: string
}

const ROLL_SETTLE_MS = 320

interface DigitSlotProps {
  char: string
  prevChar?: string
  isRolling: boolean
  direction: "up" | "down"
  rollKey: number
}

function DigitSlot({
  char,
  prevChar,
  isRolling,
  direction,
  rollKey,
}: DigitSlotProps): React.JSX.Element {
  const changed = isRolling && prevChar !== char
  const hasPrev = changed && prevChar !== undefined

  return (
    <span
      className={cn(
        "relative inline-flex h-[1.25em] items-center justify-center overflow-hidden align-bottom",
        direction === "up" ? "glass-number-roll-up" : "glass-number-roll-down"
      )}
    >
      {/* Reduced motion drops the roll, so hide the outgoing digit instead of painting it over the new one. */}
      {hasPrev && (
        <span
          key={`prev-${rollKey}-${prevChar}`}
          aria-hidden="true"
          className="glass-number-roll-exit pointer-events-none absolute inset-0 inline-flex items-center justify-center whitespace-pre motion-reduce:invisible"
        >
          {prevChar}
        </span>
      )}
      <span
        key={changed ? `cur-${rollKey}-${char}` : `cur-static-${char}`}
        className={cn(
          "inline-flex items-center justify-center whitespace-pre",
          changed && "glass-number-roll-enter"
        )}
      >
        {char}
      </span>
    </span>
  )
}

/**
 * Per-digit vertical odometer designed for live `+N -M` diff counters, timers,
 * and usage metrics.
 */
export function NumberRoll({
  value,
  prefix,
  suffix,
  format = (n) => String(Math.round(n)),
  className,
}: NumberRollProps): React.JSX.Element {
  const formatted = format(value)
  const [roll, setRoll] = React.useState<{
    value: number
    current: string
    prev: string | null
    direction: "up" | "down"
    tick: number
  }>(() => ({
    value,
    current: formatted,
    prev: null,
    direction: "up",
    tick: 0,
  }))

  if (roll.current !== formatted) {
    setRoll({
      value,
      current: formatted,
      prev: roll.current,
      direction: value >= roll.value ? "up" : "down",
      tick: roll.tick + 1,
    })
  }

  React.useEffect(() => {
    if (roll.prev === null) return
    const timer = window.setTimeout(() => {
      setRoll((r) => (r.tick === roll.tick ? { ...r, prev: null } : r))
    }, ROLL_SETTLE_MS)
    return () => window.clearTimeout(timer)
  }, [roll.prev, roll.tick])

  const isRolling = roll.prev !== null
  const chars = Array.from(roll.current)
  const prevChars = isRolling ? Array.from(roll.prev!) : []
  // Right-align characters so units/tens/hundreds compare cleanly when length changes
  const offset = chars.length - prevChars.length

  return (
    <span
      data-slot="number-roll"
      className={cn(
        "inline-flex items-baseline font-mono tabular-nums leading-none",
        className
      )}
    >
      {prefix && <span>{prefix}</span>}
      {chars.map((char, index) => {
        const prevIndex = index - offset
        const prevChar =
          prevIndex >= 0 && prevIndex < prevChars.length
            ? prevChars[prevIndex]
            : undefined
        // Position key anchored from the right (units = 0, tens = 1, ...)
        const place = chars.length - 1 - index
        return (
          <DigitSlot
            key={`place-${place}`}
            char={char}
            prevChar={prevChar}
            isRolling={isRolling}
            direction={roll.direction}
            rollKey={roll.tick}
          />
        )
      })}
      {suffix && <span>{suffix}</span>}
    </span>
  )
}
