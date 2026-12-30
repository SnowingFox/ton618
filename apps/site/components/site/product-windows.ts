import type { StaticImageData } from "next/image"

import captainDark from "./windows/desk-dark-captain.avif"
import connectorsDark from "./windows/desk-dark-connectors.avif"
import filesDark from "./windows/desk-dark-files.avif"
import fleetDark from "./windows/desk-dark-fleet.avif"
import issuesDark from "./windows/desk-dark-issues.avif"
import planDark from "./windows/desk-dark-plan.avif"
import crewDark from "./windows/desk-dark-crew.avif"
import snapshotDark from "./windows/desk-dark-snapshot.avif"
import captainLight from "./windows/desk-light-captain.avif"
import connectorsLight from "./windows/desk-light-connectors.avif"
import filesLight from "./windows/desk-light-files.avif"
import fleetLight from "./windows/desk-light-fleet.avif"
import issuesLight from "./windows/desk-light-issues.avif"
import planLight from "./windows/desk-light-plan.avif"
import crewLight from "./windows/desk-light-crew.avif"
import snapshotLight from "./windows/desk-light-snapshot.avif"
import captainPhoneDark from "./windows/phone-dark-captain.avif"
import connectorsPhoneDark from "./windows/phone-dark-connectors.avif"
import filesPhoneDark from "./windows/phone-dark-files.avif"
import fleetPhoneDark from "./windows/phone-dark-fleet.avif"
import issuesPhoneDark from "./windows/phone-dark-issues.avif"
import planPhoneDark from "./windows/phone-dark-plan.avif"
import crewPhoneDark from "./windows/phone-dark-crew.avif"
import snapshotPhoneDark from "./windows/phone-dark-snapshot.avif"
import captainPhoneLight from "./windows/phone-light-captain.avif"
import connectorsPhoneLight from "./windows/phone-light-connectors.avif"
import filesPhoneLight from "./windows/phone-light-files.avif"
import fleetPhoneLight from "./windows/phone-light-fleet.avif"
import issuesPhoneLight from "./windows/phone-light-issues.avif"
import planPhoneLight from "./windows/phone-light-plan.avif"
import crewPhoneLight from "./windows/phone-light-crew.avif"
import snapshotPhoneLight from "./windows/phone-light-snapshot.avif"

type Size = readonly [width: number, height: number]
type Shots = {
  light: StaticImageData
  dark: StaticImageData
  phoneLight: StaticImageData
  phoneDark: StaticImageData
  alt: string
  /** Pixels of the files. An import of an AVIF says 100 × 100, and the page would jump when a picture arrives. */
  size?: Size
  phoneSize?: Size
}

export const WINDOW_SIZE: Size = [2160, 1296]
export const PHONE_WINDOW_SIZE: Size = [780, 1176]

/** Real windows of the app with an invented company in it, at 2x: 1080 px wide, and 390 px for phones. */
const WINDOWS = {
  captain: {
    light: captainLight, dark: captainDark, phoneLight: captainPhoneLight, phoneDark: captainPhoneDark,
    alt: "A chat with the captain Release: three pull requests are ready to merge, and two decisions wait under Needs you",
  },
  files: {
    light: filesLight, dark: filesDark, phoneLight: filesPhoneLight, phoneDark: filesPhoneDark,
    alt: "A thread that changed one file, with the project's files open in tabs of the right panel",
  },
  snapshot: {
    light: snapshotLight, dark: snapshotDark, phoneLight: snapshotPhoneLight, phoneDark: snapshotPhoneDark, phoneSize: [780, 1120],
    alt: "The Dev environment page of a project: its environment variables and its Cloud snapshot of the main branch",
  },
  connectors: {
    light: connectorsLight, dark: connectorsDark, phoneLight: connectorsPhoneLight, phoneDark: connectorsPhoneDark, size: [2160, 920],
    alt: "The Connectors tab on the Captains page with two connected Lark bots, each with an agent of its own",
  },
  crew: {
    light: crewLight, dark: crewDark, phoneLight: crewPhoneLight, phoneDark: crewPhoneDark,
    alt: "The captain Release: the goal it was given, the three issues it made of it, its flow with a crew thread per step, and the pull requests that are ready",
  },
  plan: {
    light: planLight, dark: planDark, phoneLight: planPhoneLight, phoneDark: planPhoneDark,
    alt: "A thread in plan mode: the agent's plan waits above the message box with the buttons Request changes, View plan and Build",
  },
  fleet: {
    light: fleetLight, dark: fleetDark, phoneLight: fleetPhoneLight, phoneDark: fleetPhoneDark,
    alt: "The Fleet board: how many threads work, wait and are idle, and the captains with their crew",
  },
  issues: {
    light: issuesLight, dark: issuesDark, phoneLight: issuesPhoneLight, phoneDark: issuesPhoneDark,
    alt: "The Issues page, grouped into Needs you, In progress and In review",
  },
} satisfies Record<string, Shots>

export type WindowName = keyof typeof WINDOWS

export function windowShots(name: WindowName): Shots {
  return WINDOWS[name]
}
