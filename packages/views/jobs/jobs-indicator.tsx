import * as React from "react";
import { Check, ChevronDown, Cloud, Package, X } from "lucide-react";
import { useJobs, type BackgroundJob } from "@ton618/core";
import {
  HarnessLogo,
  Popover,
  PopoverContent,
  PopoverTrigger,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  cn,
} from "@ton618/ui";
import { useOptionalNavigation } from "../navigation";

/* -------------------------------------------------------------------------- */
/* Dismissed-job store (shared by the sidebar card stack and the floating ball) */
/* -------------------------------------------------------------------------- */

const DISMISS_STORAGE_KEY = "ton618.jobs.dismissed";
/** Finished jobs stay visible this long unless dismissed. */
const FINISHED_VISIBLE_MS = 10 * 60 * 1000;

function readDismissed(): Set<string> {
  if (typeof window === "undefined") return new Set();
  try {
    const raw = window.sessionStorage.getItem(DISMISS_STORAGE_KEY);
    const parsed: unknown = raw ? JSON.parse(raw) : [];
    return new Set(Array.isArray(parsed) ? parsed.map(String) : []);
  } catch {
    return new Set();
  }
}

let dismissed = readDismissed();
const listeners = new Set<() => void>();

function dismissJob(id: string) {
  dismissed = new Set(dismissed).add(id);
  try {
    window.sessionStorage.setItem(
      DISMISS_STORAGE_KEY,
      JSON.stringify([...dismissed].slice(-200)),
    );
  } catch {
    // storage unavailable — in-memory dismissal still works
  }
  for (const l of listeners) l();
}

function useDismissedJobs(): Set<string> {
  return React.useSyncExternalStore(
    (cb) => {
      listeners.add(cb);
      return () => listeners.delete(cb);
    },
    () => dismissed,
    () => dismissed,
  );
}

/** Re-render every `ms` so "finished N min ago" expiry is honoured. */
function useNow(ms: number): number {
  const [now, setNow] = React.useState(() => Date.now());
  React.useEffect(() => {
    const id = window.setInterval(() => setNow(Date.now()), ms);
    return () => window.clearInterval(id);
  }, [ms]);
  return now;
}

/** Running jobs + recently finished ones that haven't been dismissed. */
export function useVisibleJobs(): BackgroundJob[] {
  const jobsQuery = useJobs();
  const dismissedIds = useDismissedJobs();
  const now = useNow(30_000);

  return React.useMemo(() => {
    const list = Array.isArray(jobsQuery.data) ? jobsQuery.data : [];
    const visible = list.filter((job) => {
      if (dismissedIds.has(job.id)) return false;
      if (job.status === "running") return true;
      const finishedAt = Date.parse(job.completedAt ?? job.startedAt);
      if (Number.isNaN(finishedAt)) return true;
      return now - finishedAt < FINISHED_VISIBLE_MS;
    });
    // Running first, then newest first.
    return visible.sort((a, b) => {
      if (a.status === "running" && b.status !== "running") return -1;
      if (b.status === "running" && a.status !== "running") return 1;
      return Date.parse(b.startedAt) - Date.parse(a.startedAt);
    });
  }, [jobsQuery.data, dismissedIds, now]);
}

/* -------------------------------------------------------------------------- */
/* Primitives                                                                  */
/* -------------------------------------------------------------------------- */

function clampProgress(p: number | undefined): number {
  if (typeof p !== "number" || Number.isNaN(p)) return 0;
  return Math.min(100, Math.max(0, p));
}

const RING_R = 6;
const RING_C = 2 * Math.PI * RING_R;

/** Circular progress ring indicator using SVG stroke-dashoffset transitions. */
export function JobProgressRing({
  progress,
  status,
  className,
}: {
  progress: number;
  status: BackgroundJob["status"];
  className?: string;
}): React.JSX.Element {
  if (status === "completed") {
    return (
      <span
        className={cn(
          "grid size-4 shrink-0 place-items-center rounded-full bg-success/15 text-success",
          className,
        )}
      >
        <Check className="size-2.5" strokeWidth={3} aria-hidden="true" />
      </span>
    );
  }
  if (status === "failed") {
    return (
      <span
        className={cn(
          "grid size-4 shrink-0 place-items-center rounded-full bg-destructive-soft text-destructive",
          className,
        )}
      >
        <X className="size-2.5" strokeWidth={3} aria-hidden="true" />
      </span>
    );
  }
  const offset = RING_C * (1 - clampProgress(progress) / 100);
  return (
    <svg
      viewBox="0 0 16 16"
      className={cn("size-4 shrink-0 -rotate-90", className)}
      aria-hidden="true"
    >
      <circle
        cx="8"
        cy="8"
        r={RING_R}
        fill="none"
        stroke="currentColor"
        strokeWidth="1.5"
        className="text-border-3"
      />
      <circle
        cx="8"
        cy="8"
        r={RING_R}
        fill="none"
        stroke="currentColor"
        strokeWidth="1.5"
        strokeLinecap="round"
        strokeDasharray={RING_C}
        strokeDashoffset={offset}
        className="text-foreground/80 transition-[stroke-dashoffset] duration-500 ease-out"
      />
    </svg>
  );
}

/** Thin animated bar: width eases between updates, soft sheen while running. */
export function JobProgressBar({
  progress,
  status,
  className,
}: {
  progress: number;
  status: BackgroundJob["status"];
  className?: string;
}): React.JSX.Element {
  const value = status === "completed" ? 100 : clampProgress(progress);
  return (
    <div
      role="progressbar"
      aria-valuemin={0}
      aria-valuemax={100}
      aria-valuenow={Math.round(value)}
      className={cn(
        "relative h-[3px] w-full overflow-hidden rounded-full bg-border-1",
        className,
      )}
    >
      <div
        className={cn(
          "relative h-full overflow-hidden rounded-full transition-[width,background-color] duration-500 ease-out",
          status === "failed"
            ? "bg-destructive/70"
            : status === "completed"
              ? "bg-success/70"
              : "bg-foreground/75",
        )}
        style={{ width: `${Math.max(value, status === "running" ? 4 : 0)}%` }}
      >
        {status === "running" && <span className="progress-sheen" />}
      </div>
    </div>
  );
}

function JobKindIcon({ job }: { job: BackgroundJob }): React.JSX.Element {
  if (job.kind === "harness_install" && job.harness) {
    return <HarnessLogo harness={String(job.harness)} size={12} />;
  }
  if (job.kind === "cloud_devbox") {
    return <Cloud className="size-3 text-muted-foreground-1" aria-hidden="true" />;
  }
  return <Package className="size-3 text-muted-foreground-1" aria-hidden="true" />;
}

function jobStatusLine(job: BackgroundJob): string {
  if (job.status === "failed") return job.error || job.stage || "Failed";
  if (job.status === "completed") return job.stage || "Done";
  const pct = Math.round(clampProgress(job.progress));
  return `${job.stage || "Working"} · ${pct}%`;
}

/* -------------------------------------------------------------------------- */
/* Job card                                                                    */
/* -------------------------------------------------------------------------- */

function JobCard({
  job,
  defaultExpanded = false,
}: {
  job: BackgroundJob;
  defaultExpanded?: boolean;
}): React.JSX.Element {
  const [expanded, setExpanded] = React.useState(defaultExpanded);
  const logsRef = React.useRef<HTMLPreElement>(null);
  const logs = Array.isArray(job.logs) ? job.logs : [];
  const finished = job.status !== "running";

  // Keep the log tail in view while it streams.
  React.useEffect(() => {
    if (!expanded) return;
    const el = logsRef.current;
    if (el) el.scrollTop = el.scrollHeight;
  }, [expanded, logs.length]);

  return (
    <div
      data-slot="job-card"
      data-status={job.status}
      className="animate-rise-in group/job rounded-lg border border-border-1 bg-card/70 shadow-plate"
    >
      <div className="flex items-start gap-2 px-2 pt-2 pb-1.5">
        <JobProgressRing
          progress={job.progress}
          status={job.status}
          className="mt-px"
        />
        <button
          type="button"
          onClick={() => setExpanded((v) => !v)}
          aria-expanded={expanded}
          className="flex min-w-0 flex-1 cursor-pointer flex-col items-start gap-0.5 text-left outline-none"
        >
          <span className="flex w-full min-w-0 items-center gap-1.5">
            <JobKindIcon job={job} />
            <span className="min-w-0 flex-1 truncate text-caption font-medium text-foreground">
              {job.title}
            </span>
            <ChevronDown
              className={cn(
                "size-3 shrink-0 text-muted-foreground-2 transition-transform duration-150",
                !expanded && "-rotate-90",
              )}
              aria-hidden="true"
            />
          </span>
          <span
            className={cn(
              "w-full truncate text-micro tabular-nums",
              job.status === "failed"
                ? "text-destructive"
                : "text-muted-foreground-2",
            )}
          >
            {jobStatusLine(job)}
          </span>
        </button>
        {finished && (
          <button
            type="button"
            onClick={() => dismissJob(job.id)}
            aria-label="Dismiss"
            className="-mt-0.5 -mr-0.5 inline-flex size-5 shrink-0 cursor-pointer items-center justify-center rounded-sm text-muted-foreground-2 transition-colors hover:bg-secondary hover:text-foreground"
          >
            <X className="size-3" />
          </button>
        )}
      </div>
      <div className="px-2 pb-2">
        <JobProgressBar progress={job.progress} status={job.status} />
      </div>
      {expanded && (
        <div className="border-t border-border-1 px-2 py-1.5">
          {job.subtitle && (
            <div className="mb-1 truncate text-micro text-muted-foreground-2">
              {job.subtitle}
            </div>
          )}
          {logs.length > 0 ? (
            <pre
              ref={logsRef}
              className="max-h-36 overflow-auto font-mono text-[10.5px] leading-[1.45] break-all whitespace-pre-wrap text-muted-foreground-1"
            >
              {logs.join("\n")}
            </pre>
          ) : (
            <div className="text-micro text-muted-foreground-3">
              No output yet
            </div>
          )}
        </div>
      )}
    </div>
  );
}

/* -------------------------------------------------------------------------- */
/* Sidebar stack (expanded sidebar)                                            */
/* -------------------------------------------------------------------------- */

const MAX_VISIBLE_CARDS = 3;

/**
 * Background jobs (harness installs, cloud devbox provisioning) shown at the
 * bottom of the main sidebar, directly above the account footer.
 */
export function SidebarJobsIndicator({
  className,
}: {
  className?: string;
}): React.JSX.Element | null {
  const jobs = useVisibleJobs();
  const [showAll, setShowAll] = React.useState(false);
  if (jobs.length === 0) return null;

  const shown = showAll ? jobs : jobs.slice(0, MAX_VISIBLE_CARDS);
  const hidden = jobs.length - shown.length;
  const running = jobs.filter((j) => j.status === "running").length;

  return (
    <section
      aria-label="Background jobs"
      data-slot="sidebar-jobs"
      className={cn("flex flex-col gap-1.5 px-2 pb-2", className)}
    >
      <div className="flex items-center justify-between px-1 text-micro font-medium text-muted-foreground-2">
        <span>{running > 0 ? `Running · ${running}` : "Background jobs"}</span>
        {hidden > 0 && (
          <button
            type="button"
            onClick={() => setShowAll(true)}
            className="cursor-pointer rounded-sm px-1 text-muted-foreground-2 hover:text-foreground"
          >
            +{hidden} more
          </button>
        )}
        {showAll && jobs.length > MAX_VISIBLE_CARDS && (
          <button
            type="button"
            onClick={() => setShowAll(false)}
            className="cursor-pointer rounded-sm px-1 text-muted-foreground-2 hover:text-foreground"
          >
            Show less
          </button>
        )}
      </div>
      <div
        className={cn(
          "flex flex-col gap-1.5",
          showAll && "max-h-[50vh] overflow-y-auto",
        )}
      >
        {shown.map((job) => (
          <JobCard key={job.id} job={job} />
        ))}
      </div>
    </section>
  );
}

/* -------------------------------------------------------------------------- */
/* Floating ball (collapsed sidebar)                                           */
/* -------------------------------------------------------------------------- */

/** Small floating pill shown bottom-left when the main sidebar is collapsed. */
/** Gap kept between the pill and the screen edge / composer, in px. */
const PILL_GAP = 12;

/**
 * Keeps the floating pill clear of a bottom-anchored composer (phones and
 * narrow windows, where the composer spans the full width). Returns the
 * distance from the viewport bottom the pill should sit at, or null when the
 * default position is free.
 */
function useComposerClearance(
  pillRef: React.RefObject<HTMLDivElement | null>,
  enabled: boolean,
): number | null {
  const pathname = useOptionalNavigation()?.pathname;
  const [lift, setLift] = React.useState<number | null>(null);

  React.useEffect(() => {
    if (!enabled || typeof window === "undefined") {
      setLift(null);
      return;
    }
    let observed: Element | null = null;
    let ro: ResizeObserver | null = null;
    let frame = 0;

    const measure = () => {
      cancelAnimationFrame(frame);
      frame = requestAnimationFrame(() => {
        const composer = document.querySelector('[data-slot="composer-card"]');
        if (composer !== observed) {
          ro?.disconnect();
          observed = composer;
          if (composer && typeof ResizeObserver !== "undefined") {
            ro = new ResizeObserver(measure);
            ro.observe(composer);
          }
        }
        const pill = pillRef.current?.getBoundingClientRect();
        if (!composer || !pill) {
          setLift(null);
          return;
        }
        const c = composer.getBoundingClientRect();
        const vh = window.innerHeight;
        const pillTopAtRest = vh - PILL_GAP - pill.height;
        const overlapsX = c.left < pill.right && c.right > pill.left;
        const overlapsY = c.bottom > pillTopAtRest - PILL_GAP && c.top < vh;
        setLift(overlapsX && overlapsY ? Math.round(vh - c.top + PILL_GAP) : null);
      });
    };

    measure();
    // Route content mounts after navigation; re-check once it has settled.
    const late = window.setTimeout(measure, 400);
    window.addEventListener("resize", measure);
    window.visualViewport?.addEventListener("resize", measure);
    return () => {
      cancelAnimationFrame(frame);
      window.clearTimeout(late);
      ro?.disconnect();
      window.removeEventListener("resize", measure);
      window.visualViewport?.removeEventListener("resize", measure);
    };
  }, [enabled, pathname, pillRef]);

  return lift;
}

/**
 * Background jobs as a small floating pill. Always used on phones/tablets
 * (the sidebar lives in a drawer there); on desktop only while the sidebar is
 * collapsed (`desktop`).
 */
export function FloatingJobsIndicator({
  className,
  desktop = true,
}: {
  className?: string;
  /** Show on `md+` too (pass false while the desktop sidebar is visible). */
  desktop?: boolean;
}): React.JSX.Element | null {
  const jobs = useVisibleJobs();
  const pillRef = React.useRef<HTMLDivElement>(null);
  const lift = useComposerClearance(pillRef, jobs.length > 0);
  if (jobs.length === 0) return null;

  const runningJobs = jobs.filter((j) => j.status === "running");
  const failed = jobs.some((j) => j.status === "failed");
  const aggregate =
    runningJobs.length > 0
      ? runningJobs.reduce((sum, j) => sum + clampProgress(j.progress), 0) /
        runningJobs.length
      : 100;
  const ballStatus: BackgroundJob["status"] =
    runningJobs.length > 0 ? "running" : failed ? "failed" : "completed";
  const label =
    runningJobs.length > 0
      ? `${runningJobs.length} running`
      : failed
        ? "Job failed"
        : "Jobs done";

  return (
    <div
      ref={pillRef}
      data-slot="floating-jobs"
      style={{
        bottom:
          lift !== null
            ? `${lift}px`
            : `calc(${PILL_GAP}px + env(safe-area-inset-bottom, 0px))`,
      }}
      className={cn(
        "fixed left-[calc(0.75rem+env(safe-area-inset-left,0px))] z-40 transition-[bottom] duration-200 md:left-4",
        !desktop && "md:hidden",
        className,
      )}
    >
      <Popover>
        <Tooltip>
          <TooltipTrigger
            render={
              <PopoverTrigger
                render={
                  <button
                    type="button"
                    aria-label={`Background jobs: ${label}`}
                    className="animate-rise-in flex h-8 cursor-pointer items-center gap-1.5 rounded-full border border-border-2 bg-popover pr-3 pl-2 text-micro font-medium text-foreground shadow-overlay transition-colors hover:bg-card-hover max-md:h-7 max-md:pr-2.5 max-md:pl-1.5"
                  />
                }
              />
            }
          >
            <JobProgressRing progress={aggregate} status={ballStatus} />
            <span className="tabular-nums">{label}</span>
          </TooltipTrigger>
          <TooltipContent side="right">Background jobs</TooltipContent>
        </Tooltip>
        <PopoverContent
          side="top"
          align="start"
          sideOffset={8}
          className="w-[min(18rem,calc(100vw-1.5rem))] gap-1.5 p-2"
        >
          <div className="px-1 text-micro font-medium text-muted-foreground-2">
            Background jobs
          </div>
          <div className="flex max-h-[60vh] flex-col gap-1.5 overflow-y-auto">
            {jobs.map((job) => (
              <JobCard key={job.id} job={job} />
            ))}
          </div>
        </PopoverContent>
      </Popover>
    </div>
  );
}
