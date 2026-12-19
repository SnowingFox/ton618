import * as React from "react";
import { Check, ChevronRight, X } from "lucide-react";
import type { BackgroundJob } from "@ton618/core";
import { Button, SpinningLoader, TextShimmer, cn } from "@ton618/ui";

const SWEEP_KEYFRAMES = `@keyframes ton618-job-sweep{0%{transform:translateX(-100%)}100%{transform:translateX(250%)}}`;

/**
 * Thin neutral progress rail. Width eases between server updates; while running a soft
 * highlight sweeps across the filled part so slow stages still read as alive.
 */
export function JobProgressBar({
  progress,
  status,
  className,
}: {
  progress: number;
  status: BackgroundJob["status"];
  className?: string;
}): React.JSX.Element {
  const pct = Math.max(status === "running" ? 4 : 0, Math.min(100, progress));
  return (
    <div
      role="progressbar"
      aria-valuemin={0}
      aria-valuemax={100}
      aria-valuenow={Math.round(pct)}
      className={cn(
        "relative h-1 w-full overflow-hidden rounded-full bg-secondary",
        className,
      )}
    >
      <style href="ton618-job-sweep" precedence="default">
        {SWEEP_KEYFRAMES}
      </style>
      <div
        className={cn(
          "relative h-full overflow-hidden rounded-full transition-[width] duration-700 ease-out motion-reduce:transition-none",
          status === "failed" ? "bg-destructive/70" : "bg-foreground/80",
        )}
        style={{ width: `${status === "completed" ? 100 : pct}%` }}
      >
        {status === "running" && (
          <span
            aria-hidden="true"
            className="absolute inset-y-0 left-0 w-1/2 bg-gradient-to-r from-transparent via-background/45 to-transparent motion-reduce:hidden"
            style={{ animation: "ton618-job-sweep 1.4s linear infinite" }}
          />
        )}
      </div>
    </div>
  );
}

export function JobStatusIcon({
  status,
  size = 14,
}: {
  status: BackgroundJob["status"];
  size?: number;
}): React.JSX.Element {
  if (status === "running") {
    return <SpinningLoader size={size} className="text-muted-foreground-1" />;
  }
  if (status === "failed") {
    return (
      <span className="flex items-center justify-center rounded-full bg-destructive-soft text-destructive" style={{ width: size, height: size }}>
        <X className="size-2.5" strokeWidth={2.5} />
      </span>
    );
  }
  return (
    <span className="flex items-center justify-center rounded-full bg-foreground text-background" style={{ width: size, height: size }}>
      <Check className="size-2.5" strokeWidth={3} />
    </span>
  );
}

/**
 * One background job with stage readout, animated progress and an expandable log tail.
 * Mirrors the job indicator rows so devbox / harness screens show the same live state.
 */
export function JobProgressRow({
  job,
  className,
  showTitle = true,
  defaultLogsOpen = false,
}: {
  job: BackgroundJob;
  className?: string;
  showTitle?: boolean;
  defaultLogsOpen?: boolean;
}): React.JSX.Element {
  const [logsOpen, setLogsOpen] = React.useState(defaultLogsOpen);
  const logs = job.logs ?? [];
  const running = job.status === "running";
  const stage =
    job.status === "failed"
      ? job.error || job.stage || "Failed"
      : job.status === "completed"
        ? job.stage || "Done"
        : job.stage || "Working";

  return (
    <div data-slot="job-progress-row" className={cn("flex flex-col gap-1.5", className)}>
      <div className="flex min-w-0 items-center gap-2">
        <JobStatusIcon status={job.status} />
        {showTitle && (
          <span className="min-w-0 shrink truncate text-caption font-medium text-foreground">
            {job.title}
          </span>
        )}
        <span
          className={cn(
            "min-w-0 flex-1 truncate text-caption",
            job.status === "failed" ? "text-destructive" : "text-muted-foreground-2",
          )}
          title={stage}
        >
          {running ? <TextShimmer tone="tertiary">{stage}</TextShimmer> : stage}
        </span>
        <span className="shrink-0 font-mono text-micro text-muted-foreground-2 tabular-nums">
          {job.status === "completed" ? "100%" : `${Math.round(job.progress)}%`}
        </span>
        {logs.length > 0 && (
          <Button
            type="button"
            variant="ghost"
            size="xs"
            onClick={() => setLogsOpen((v) => !v)}
            aria-expanded={logsOpen}
            className="h-auto min-h-0 shrink-0 rounded px-1 py-0 text-micro text-muted-foreground-2 hover:text-foreground"
          >
            <ChevronRight
              className={cn(
                "size-3 transition-transform duration-150",
                logsOpen && "rotate-90",
              )}
            />
            <span>Logs</span>
          </Button>
        )}
      </div>
      <JobProgressBar progress={job.progress} status={job.status} />
      {logsOpen && logs.length > 0 && (
        <pre className="max-h-32 overflow-auto rounded-md border border-border-1 bg-section px-2.5 py-2 font-mono text-[11px] leading-[16px] whitespace-pre-wrap text-muted-foreground-1">
          {logs.slice(-12).join("\n")}
        </pre>
      )}
    </div>
  );
}
