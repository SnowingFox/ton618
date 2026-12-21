import { IssueRing } from "../hero-app/glyphs"
import { Section, SectionHeader } from "../primitives"
import { CrewBoard } from "./crew-board"
import { DiagramPlayback } from "./diagram-playback"
import { SharedContext } from "./shared-context"
import styles from "./workstream.module.css"

const teammates = [
  { name: "Priya", role: "Engineer", portrait: "/images/priya.webp" },
  { name: "Jon", role: "Designer", portrait: "/images/jon.webp" },
  { name: "Marcus", role: "PM", portrait: "/images/marcus.webp" },
]

function Teammates() {
  return (
    <div className={styles.layer}>
      <h3 className={styles.label}>Teammates</h3>
      <ul className="grid grid-cols-3 gap-1.5 sm:gap-3 min-[800px]:px-[11px]">
        {teammates.map(({ name, role, portrait }) => (
          <li key={name} className="relative flex flex-col items-center rounded-[10px] border border-border-2 bg-card px-1 py-2.5 sm:flex-row sm:gap-2 sm:px-3">
            <img
              src={portrait}
              alt=""
              width={24}
              height={24}
              loading="lazy"
              decoding="async"
              className="mb-1 size-6 shrink-0 rounded-full object-cover ring-[0.5px] ring-border-2 sm:mb-0"
            />
            <span className="font-[550]">{name}</span>
            <span className="text-[12px] text-muted-foreground sm:text-[13px]">{role}</span>
            <span aria-hidden className={styles.wire}><span /></span>
          </li>
        ))}
      </ul>
    </div>
  )
}

/** A 16 × 16 Saturn on a constant dark sky, even when the Workstream bar inverts. */
function Saturn() {
  return (
    <svg aria-hidden width="32" height="32" viewBox="0 0 16 16" shapeRendering="crispEdges" className="shrink-0 rounded-[7px]">
      <rect width="16" height="16" fill="#343139" />
      <path fill="#ac6e48" d="M6 3h4v1h2v2h1v4h-1v2h-2v1H6v-1H4v-2H3V6h1V4h2zM2 8h1v1H2zM11 3h1v1h-1z" />
      <path fill="#e7a953" d="M4 5h8v2h-1v1h2v1h-1v1h-2v1H8v1H5v-2H3V6h1zM12 3h2v1h-2zM3 11h2v1H3z" />
      <path fill="#ffdb86" d="M6 3h4v1h1v2h-1v1H7v1H5v1H3V6h1V4h2zM13 4h2v2h-1V5h-1zM1 9h1v2H1zM2 11h1v1H2z" />
      <path fill="#fff3c1" d="M6 3h3v1H8v1H4V4h2zM3 6h1v1H3zM2 10h3V9h2V8h2V7h2V6h2V5h1v2h-2v1h-2v1H8v1H6v1H2z" />
      <path className={styles.star} fill="#fff3c1" d="M2 1h1v1h1v1H3v1H2V3H1V2h1zM13 12h1v1h-1z" />
    </svg>
  )
}

function Workstream() {
  return (
    <div className={styles.layer}>
      <h3 className={styles.label}>Workstream</h3>
      <div className="relative flex flex-wrap items-center gap-x-2.5 gap-y-1 rounded-[11px] bg-primary p-2 pr-4 text-primary-foreground">
        <Saturn />
        <span className="mr-auto font-[550]">Migrate to Billing v2</span>
        <span className="flex items-center gap-3 pl-[42px] text-[12px] min-[540px]:pl-0">
          <span className="rounded-md border border-current/20 bg-current/5 px-1.5 py-0.5 font-mono">
            <span className="sr-only">Tracking issue </span>TON-42
          </span>
          <span className="flex items-center gap-1.5">
            <IssueRing state="in_progress" size={13} className="text-amber-300 dark:text-amber-700" />
            In progress
          </span>
        </span>
        <span aria-hidden className={`${styles.wire} ${styles.streamWire}`}><span /></span>
      </div>
    </div>
  )
}

export function WorkstreamDiagram() {
  return (
    <Section id="workstreams" aria-labelledby="workstreams-title">
      <div className="relative">
        <SectionHeader id="workstreams-title" eyebrow="Workstreams & crew" title="A Captain for the whole team." />
        <DiagramPlayback>
          <figcaption className="sr-only">
            Priya, Jon and Marcus share a Workstream for the Billing v2 migration.
            Their Captain tracks the goal in one issue and assigns tasks to a crew
            with access to the same files, tools and decisions.
          </figcaption>
          <Teammates />
          <Workstream />
          <CrewBoard />
          <SharedContext />
        </DiagramPlayback>
      </div>
    </Section>
  )
}
