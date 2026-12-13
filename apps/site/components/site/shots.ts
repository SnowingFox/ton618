// The shared master screenshot set lives in docs/images/ (captured for the
// README and the docs). Importing it here keeps the site on the same images,
// and Next resizes them per viewport.
import captain from "../../../../docs/images/captain.webp"
import diffDark from "../../../../docs/images/diff-dark.webp"
import fleet from "../../../../docs/images/fleet.webp"
import machines from "../../../../docs/images/machines.webp"
import models from "../../../../docs/images/models.webp"
import phoneFleet from "../../../../docs/images/phone-fleet.webp"
import plan from "../../../../docs/images/plan.webp"
import slash from "../../../../docs/images/slash.webp"
import subagents from "../../../../docs/images/subagents.webp"
import thread from "../../../../docs/images/thread.webp"

export const SHOTS = {
  captain,
  diffDark,
  fleet,
  machines,
  models,
  phoneFleet,
  plan,
  slash,
  subagents,
  thread,
} as const

export type ShotName = keyof typeof SHOTS
