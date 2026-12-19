import * as React from "react"

import { cn } from "../../lib/utils"
import { DotGridLoader } from "../glass/dot-grid-loader"

/**
 * One vocabulary for every "is this set up?" state in the product (TON-146): devices, model
 * connections, projects and their checkouts, GitHub, Lark. A state is a small dot and a short
 * label, optionally a muted detail and one quiet action. Flat and monochrome: the dot carries
 * the meaning, text stays neutral, and nothing is red or blue.
 *
 * - `detecting`  looking for it (probe running). Pixel loader + shimmering label.
 * - `working`    a step the user started is running (adding, cloning, connecting).
 * - `found`      detected but not in use yet; the user decides (hollow dot + "Connect").
 * - `connected`  in use and healthy (green dot). Also "Online", "Ready", "Added".
 * - `signed_out` installed but not signed in, or the sign-in expired (grey dot).
 * - `offline`    set up, but not reachable right now (grey dot).
 * - `off`        set up and turned off by the user (dashed ring).
 * - `missing`    not found on this computer (no dot, muted label).
 * - `error`      something failed and needs a fix (muted error dot; the label stays neutral).
 */
export type SetupStateKind =
  | "detecting"
  | "working"
  | "found"
  | "connected"
  | "signed_out"
  | "offline"
  | "off"
  | "missing"
  | "error"

/** Default labels; every caller may pass its own ("Online", "Found on MacBook", "Cloning 46%"). */
export const SETUP_STATE_LABELS: Record<SetupStateKind, string> = {
  detecting: "Checking",
  working: "Setting up",
  found: "Found",
  connected: "Connected",
  signed_out: "Signed out",
  offline: "Offline",
  off: "Off",
  missing: "Not found",
  error: "Needs attention",
}

const DOT_CLASS: Record<Exclude<SetupStateKind, "detecting" | "working">, string> = {
  found: "border border-muted-foreground-2 bg-transparent",
  connected: "bg-success",
  signed_out: "bg-muted-foreground-3",
  offline: "bg-muted-foreground-3",
  off: "border border-dashed border-muted-foreground-3 bg-transparent",
  missing: "hidden",
  error: "bg-destructive/60",
}

/** Busy states animate; everything else is a still dot. */
export function isSetupStateBusy(state: SetupStateKind): boolean {
  return state === "detecting" || state === "working"
}

/** The state's glyph alone: a 6px dot in a fixed 10px slot (or the pixel loader when busy). */
export function SetupStateDot({
  state,
  className,
}: {
  state: SetupStateKind
  className?: string
}): React.JSX.Element {
  return (
    <span
      aria-hidden="true"
      data-slot="setup-state-dot"
      data-state={state}
      className={cn("inline-flex size-2.5 shrink-0 items-center justify-center", className)}
    >
      {isSetupStateBusy(state) ? (
        <DotGridLoader size={10} className="text-muted-foreground-2" label="" aria-hidden="true" />
      ) : (
        <span
          className={cn(
            "size-1.5 rounded-full",
            DOT_CLASS[state as Exclude<SetupStateKind, "detecting" | "working">]
          )}
        />
      )}
    </span>
  )
}

export interface SetupStateProps extends Omit<React.ComponentProps<"span">, "children"> {
  state: SetupStateKind
  /** Defaults to SETUP_STATE_LABELS[state]. */
  label?: React.ReactNode
  /** Muted text after the label ("signed in as ana@acme.dev", "seen 3m ago"). */
  detail?: React.ReactNode
  /** One quiet inline action after a middle dot (a text link or an xs button). */
  action?: React.ReactNode
  /** `micro` for dense rows (device and connection subtitles), `caption` otherwise. */
  size?: "micro" | "caption"
  /** Announce changes (the setup the user is watching right now). */
  live?: boolean
}

/**
 * Dot + label (+ detail, + action) on one line with a fixed line box, so switching state never
 * moves the row. Use it wherever something is detected, connected or set up.
 */
export function SetupState({
  state,
  label,
  detail,
  action,
  size = "caption",
  live = false,
  className,
  ...props
}: SetupStateProps): React.JSX.Element {
  const busy = isSetupStateBusy(state)
  const text = label ?? SETUP_STATE_LABELS[state]
  return (
    <span
      data-slot="setup-state"
      data-state={state}
      role={live ? "status" : undefined}
      aria-live={live ? "polite" : undefined}
      className={cn(
        "inline-flex min-w-0 items-center gap-1.5",
        size === "micro" ? "min-h-[15px] text-micro" : "min-h-4 text-caption",
        className
      )}
      {...props}
    >
      {state !== "missing" && <SetupStateDot state={state} />}
      <span
        data-slot="setup-state-label"
        className={cn(
          "shrink-0 truncate",
          busy
            ? "galaxia-shimmer"
            : state === "error" || state === "connected"
              ? "text-foreground/85"
              : "text-muted-foreground-1"
        )}
      >
        {text}
      </span>
      {detail ? (
        <span data-slot="setup-state-detail" className="min-w-0 truncate text-muted-foreground-2">
          {detail}
        </span>
      ) : null}
      {action ? (
        <>
          <span aria-hidden="true" className="shrink-0 text-muted-foreground-3">
            ·
          </span>
          <span className="inline-flex shrink-0 items-center">{action}</span>
        </>
      ) : null}
    </span>
  )
}

/**
 * A quiet inline action for SetupState ("Connect", "Retry", "Sign in"): underlined on hover,
 * foreground text, never a colored link.
 */
export function SetupStateAction({
  className,
  type = "button",
  ...props
}: React.ComponentProps<"button">): React.JSX.Element {
  return (
    <button
      type={type}
      data-slot="setup-state-action"
      className={cn(
        "cursor-pointer font-medium text-foreground underline-offset-2 outline-none hover:underline focus-visible:underline disabled:pointer-events-none disabled:opacity-50",
        className
      )}
      {...props}
    />
  )
}

export interface SetupRowProps extends Omit<React.ComponentProps<"div">, "title"> {
  /** Leading icon or logo, shown in a 32px tile. */
  icon: React.ReactNode
  title: React.ReactNode
  /** Short meta after the title ("Personal", "arm64"). */
  meta?: React.ReactNode
  state: SetupStateKind
  stateLabel?: React.ReactNode
  stateDetail?: React.ReactNode
  /** Trailing control (Connect / Add this Mac / a menu). Keep one primary action per row. */
  action?: React.ReactNode
  /** Dim the icon when the thing is not in use (found, signed out, missing, off). */
  dimIcon?: boolean
}

/**
 * The shared row for setup lists: icon tile, title, a SetupState line under it, one trailing
 * action. Used by the Add a device dialog, Models → Connections and onboarding, so a device, a
 * subscription and a checkout read the same way in every state.
 */
export function SetupRow({
  icon,
  title,
  meta,
  state,
  stateLabel,
  stateDetail,
  action,
  dimIcon,
  className,
  ...props
}: SetupRowProps): React.JSX.Element {
  const dim =
    dimIcon ?? (state === "found" || state === "signed_out" || state === "missing" || state === "off")
  return (
    <div
      data-slot="setup-row"
      data-state={state}
      className={cn("flex min-w-0 items-center gap-3 px-4 py-3", className)}
      {...props}
    >
      <span
        className={cn(
          "flex size-8 shrink-0 items-center justify-center rounded-md bg-secondary text-muted-foreground-1 transition-opacity [&_svg:not([class*='size-'])]:size-4",
          dim && "opacity-60"
        )}
      >
        {icon}
      </span>
      <div className="flex min-w-0 flex-1 flex-col gap-0.5">
        <div className="flex min-w-0 items-center gap-2">
          <span className="truncate text-label font-medium text-foreground">{title}</span>
          {meta ? (
            <span className="shrink-0 text-caption text-muted-foreground-2">{meta}</span>
          ) : null}
        </div>
        <SetupState state={state} label={stateLabel} detail={stateDetail} size="micro" />
      </div>
      {action ? <div className="flex shrink-0 items-center gap-1.5">{action}</div> : null}
    </div>
  )
}
