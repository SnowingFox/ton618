"use client"

import { useState } from "react"
import { Cloud, Laptop } from "lucide-react"

import { IssueRing, type IssueState } from "../hero-app/glyphs"
import styles from "./workstream.module.css"

const columns = [
  {
    label: "In progress",
    state: "in_progress",
    tasks: [{ title: "Write the cutover plan" }],
  },
  {
    label: "In review",
    state: "in_review",
    tasks: [{ title: "Map coupons to v2", local: true }, { title: "Reconcile invoices" }],
  },
  {
    label: "Done",
    state: "done",
    tasks: [{ title: "Restyle invoice emails" }, { title: "Fix invoice PDFs", local: true }],
  },
] as const

function Task({ title, state, local }: { title: string; state: IssueState; local?: boolean }) {
  const Machine = local ? Laptop : Cloud
  return (
    <li className={styles.task}>
      <IssueRing state={state} size={13} />
      {title}
      <Machine aria-label={local ? "Device" : "Cloud"} className="ml-auto size-3.5 shrink-0 text-faint" />
    </li>
  )
}

/**
 * The connector pixel is the board clock. Only this small subtree updates, once
 * per trip, and pausing CSS also freezes the remaining time until the next move.
 * Start on Done so the server and motion-free example have the same 1/2/3 split.
 */
export function CrewBoard() {
  const [step, setStep] = useState(0)
  const active = (step + columns.length - 1) % columns.length
  return (
    <div className={styles.layer}>
      <h3 className={styles.label}>Crew</h3>
      <div className="relative">
        <div className={styles.board}>
          {columns.map(({ label, state, tasks }, index) => {
            const current = index === active
            const previous = step > 0 && (index + 1) % columns.length === active
            const count = tasks.length + Number(current)
            return (
              <div
                key={state}
                className={styles.column}
                data-active={current || undefined}
                data-move={step === 0 ? undefined : current ? "in" : previous ? "out" : undefined}
              >
                <h4 className={styles.label}>
                  {label}
                  {current && <span aria-hidden className="ml-2 size-[5px] bg-attention" />}
                  <span key={count} className="ml-auto w-4 text-right font-medium tabular-nums">{count}</span>
                </h4>
                <ul>
                  {current && <Task title="Show v2 receipts" state={state} />}
                  {tasks.map((task) => <Task key={task.title} {...task} state={state} />)}
                </ul>
              </div>
            )
          })}
        </div>
        <span aria-hidden className={styles.wire}>
          <span onAnimationIteration={() => setStep((n) => n + 1)} />
        </span>
      </div>
    </div>
  )
}
