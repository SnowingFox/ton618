// The shared master screenshot set lives in docs/images/ (captured for the
// README and the docs; docs/images/README.md says what each one shows).
// Importing it here keeps the site on the same images, and Next resizes them
// per viewport.
import activity from "../../../../docs/images/activity.webp"
import approval from "../../../../docs/images/approval.webp"
import botSetup from "../../../../docs/images/bot-setup.webp"
import browser from "../../../../docs/images/browser.webp"
import captain from "../../../../docs/images/captain.webp"
import cli from "../../../../docs/images/cli.webp"
import connectors from "../../../../docs/images/connectors.webp"
import diffDark from "../../../../docs/images/diff-dark.webp"
import diffLight from "../../../../docs/images/diff-light.webp"
import fleet from "../../../../docs/images/fleet.webp"
import homeDark from "../../../../docs/images/home-dark.webp"
import homeLight from "../../../../docs/images/home-light.webp"
import integrations from "../../../../docs/images/integrations.webp"
import issueDetail from "../../../../docs/images/issue-detail.webp"
import issues from "../../../../docs/images/issues.webp"
import machines from "../../../../docs/images/machines.webp"
import modelPicker from "../../../../docs/images/model-picker.webp"
import models from "../../../../docs/images/models.webp"
import phoneFleet from "../../../../docs/images/phone-fleet.webp"
import phoneThread from "../../../../docs/images/phone-thread.webp"
import plan from "../../../../docs/images/plan.webp"
import prs from "../../../../docs/images/prs.webp"
import question from "../../../../docs/images/question.webp"
import slash from "../../../../docs/images/slash.webp"
import subagents from "../../../../docs/images/subagents.webp"
import thread from "../../../../docs/images/thread.webp"

export const SHOTS = {
  activity,
  approval,
  botSetup,
  browser,
  captain,
  cli,
  connectors,
  diffDark,
  diffLight,
  fleet,
  homeDark,
  homeLight,
  integrations,
  issueDetail,
  issues,
  machines,
  modelPicker,
  models,
  phoneFleet,
  phoneThread,
  plan,
  prs,
  question,
  slash,
  subagents,
  thread,
} as const

export type ShotName = keyof typeof SHOTS
