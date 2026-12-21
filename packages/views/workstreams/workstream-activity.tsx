import * as React from "react";
import { workstreamSeatOffsets } from "./workstream-preview-model";

// All positions are whole CSS pixels. Without motion the SVG attributes show
// a still diagram with one completed, one working and one queued task.
const motion = `
@media (prefers-reduced-motion: no-preference) {
  @keyframes ws-gather {
    0% { opacity: 0; transform: translate(0, 0); animation-timing-function: steps(5) }
    3% { opacity: 1 }
    12% { transform: translate(0, 10px); animation-timing-function: steps(23) }
    24% { transform: translate(var(--gather), 10px); animation-timing-function: steps(7) }
    32% { opacity: 1; transform: translate(var(--gather), 24px) }
    36%, 100% { opacity: 0; transform: translate(var(--gather), 24px) }
  }
  @keyframes ws-distribute {
    0%, 34% { opacity: 0; transform: translate(0, 0) }
    38% { opacity: 1 }
    50% { transform: translate(0, 10px); animation-timing-function: steps(23) }
    72% { transform: translate(var(--branch), 10px); animation-timing-function: steps(8) }
    92% { opacity: 1; transform: translate(var(--branch), 26px) }
    96%, 100% { opacity: 0; transform: translate(var(--branch), 26px) }
  }
  @keyframes ws-task {
    0% { transform: translateY(0) }
    25% { transform: translateY(-12px) }
    42% { transform: translateY(-24px) }
    58% { transform: translateY(-36px) }
    75% { transform: translateY(-48px) }
  }
  @keyframes ws-twinkle {
    0%, 60%, 100% { opacity: .12 }
    80% { opacity: .7 }
  }
  .ws-gather { animation: ws-gather 4.8s steps(10) infinite }
  .ws-distribute { animation: ws-distribute 4.8s steps(10) infinite }
  .ws-task { animation: ws-task 9.6s steps(1) infinite }
  .ws-twinkle { animation: ws-twinkle 6s steps(5) infinite }
}
`;

export function CanvasStars() {
  return (
    <div className="pointer-events-none absolute inset-0 overflow-hidden text-muted-foreground-2">
      <style href="workstream-activity" precedence="default">{motion}</style>
      {[[4, 7], [15, 5], [21, 9], [2, 17], [22, 20], [5, 26], [16, 28], [12, 33]].map(([x, y], i) => (
        <svg
          key={i}
          className="ws-twinkle absolute opacity-30"
          style={{ left: x * 14 + 4, top: y * 14 + 4, animationDelay: `-${i * 0.85}s` }}
          width="6" height="6" viewBox="0 0 6 6" shapeRendering="crispEdges" fill="currentColor"
        >
          <rect x="2" width="2" height="6" />
          <rect y="2" width="6" height="2" />
        </svg>
      ))}
    </div>
  );
}

const SEATS = workstreamSeatOffsets();

/**
 * Dashed pixel wiring with travelling packets. `gather` joins the people seats above into the
 * workstream node; `branch` hands the work from the node out to the crew slots below. Both use
 * the same 46px seat pitch, so packets line up with avatars and crew slots.
 */
export function PacketLink({ kind }: { kind: "gather" | "branch" }) {
  const gather = kind === "gather";
  return (
    <svg
      width="132" height={gather ? 28 : 30} shapeRendering="crispEdges"
      className="shrink-0 text-violet-500 dark:text-violet-300"
    >
      <path
        d={gather ? "M20 0V12H112V0 M66 0V28" : "M66 0V30 M20 30V12H112V30"}
        fill="none" stroke="var(--border-3)" strokeDasharray="2 2"
      />
      {SEATS.map((offset) => (
        <rect
          key={offset} x={gather ? 64 + offset : 64} y="0" width="4" height="4" fill="currentColor" opacity="0"
          className={gather ? "ws-gather" : "ws-distribute"}
          style={{ [gather ? "--gather" : "--branch"]: `${gather ? -offset : offset}px` } as React.CSSProperties}
        />
      ))}
    </svg>
  );
}

export function CrewActivity({ slot }: { slot: number }) {
  return (
    <span className="grid h-6 w-10 place-items-center rounded-md border-[0.5px] border-dashed border-border-3 bg-card/80">
      <svg width="24" height="12" viewBox="0 0 24 12" shapeRendering="crispEdges" className="overflow-hidden">
        <g
          className="ws-task"
          style={{ animationDelay: `-${(2 - slot) * 3.2 + 1}s` }}
          transform={`translate(0 ${[-48, -24, 0][slot]})`}
        >
          <path d="M5 5h3v3H5zM11 5h3v3h-3zM17 5h3v3h-3z" fill="var(--muted-foreground-3)" />
          {[1, 2, 3].map((step) => (
            <g key={step} transform={`translate(0 ${step * 12 + 4})`} fill="currentColor" className="text-violet-500 dark:text-violet-300">
              {[0, 1, 2, 3].map((block) => (
                <rect key={block} x={1 + block * 6} width="4" height="5" opacity={block < step ? 1 : 0.2} />
              ))}
            </g>
          ))}
          <path
            d="M6 53h2v2h2v2h2v-2h2v-2h2v-2h2v-2h2v4h-2v2h-2v2h-2v2h-4v-2H8v-2H6z"
            className="fill-emerald-600 dark:fill-emerald-400"
          />
        </g>
      </svg>
    </span>
  );
}
