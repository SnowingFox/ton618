import * as React from "react";
import {
  useProjectCloudSnapshot,
  useProjectCloudSnapshotLog,
  useRebuildCloudSnapshot,
  type CloudProjectSnapshot,
} from "@ton618/core";
import {
  Button,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogTitle,
  DotGridLoader,
  DurationRoll,
  Skeleton,
  TextShimmer,
  cn,
  toast,
} from "@ton618/ui";
import { formatRelativeTimeAgo } from "../common/format";
import { formatBytes } from "../cloud/cloud-model";
import { useNow } from "../machines/use-live-ui";

/**
 * One project, one Cloud snapshot (TON-204, design §8.5): a single quiet row instead of a build
 * list. New cloud sandboxes for the project start from it.
 *
 *   Cloud snapshot   Updated 2h ago · main @ 4f2c1a9 · 1.2 GB                 Rebuild
 *   Cloud snapshot   Building… 1m 12s ⣿ (previous snapshot still used)        View log
 *   Cloud snapshot   • Last rebuild failed · using snapshot from 3d ago        View log · Rebuild
 *   Cloud snapshot   None yet · built on first cloud thread                    Build now
 */
export function CloudSnapshotRow({
  projectId,
  canRebuild,
}: {
  projectId: string;
  canRebuild: boolean;
}): React.JSX.Element {
  const query = useProjectCloudSnapshot(projectId);
  const rebuild = useRebuildCloudSnapshot();
  const [logOpen, setLogOpen] = React.useState(false);
  const snap = query.data;
  const building = snap?.status === "building" || snap?.status === "queued";
  const now = useNow(1000, building);

  const doRebuild = () =>
    rebuild.mutate(
      { projectId },
      {
        onSuccess: () => toast.success("Rebuilding the Cloud snapshot"),
        onError: (e) => toast.error(e.message),
      },
    );

  return (
    <div data-slot="cloud-snapshot-row" data-status={snap?.status ?? "loading"} className="flex min-h-12 items-center gap-3 px-4 py-2.5">
      <span className="w-28 shrink-0 text-label text-foreground">Cloud snapshot</span>
      {query.isLoading ? (
        <>
          <Skeleton className="h-3.5 w-56 max-w-full rounded-[3px]" />
          <Skeleton className="ml-auto h-7 w-16 rounded-[4px]" />
        </>
      ) : query.isError || !snap ? (
        <span className="min-w-0 flex-1 truncate text-caption text-muted-foreground-2">
          Couldn't load the snapshot. {query.error?.message}
        </span>
      ) : (
        <>
          <span className="min-w-0 flex-1 text-caption text-muted-foreground-2">
            <SnapshotStatusText snap={snap} now={now} />
          </span>
          <span className="flex shrink-0 items-center gap-0.5">
            {snap.supported && (building || snap.status === "failed" || snap.logTail) && (
              <Button variant="ghost" size="sm" onClick={() => setLogOpen(true)}>
                View log
              </Button>
            )}
            {snap.supported && snap.enabled && canRebuild && !building && (
              <Button variant="ghost" size="sm" disabled={rebuild.isPending} onClick={doRebuild}>
                {rebuild.isPending && <DotGridLoader size={9} label="Starting build" />}
                {snap.status === "none" ? "Build now" : "Rebuild"}
              </Button>
            )}
          </span>
        </>
      )}
      {snap && <SnapshotLogSheet projectId={projectId} snap={snap} open={logOpen} onOpenChange={setLogOpen} />}
    </div>
  );
}

function SnapshotStatusText({ snap, now }: { snap: CloudProjectSnapshot; now: number }): React.JSX.Element {
  if (!snap.supported) return <span>Snapshots aren't available with this provider; each sandbox sets up from scratch.</span>;
  if (!snap.enabled) return <span>Off · each sandbox sets up from scratch</span>;
  const source = [
    snap.sourceBranch && snap.sourceCommit
      ? `${snap.sourceBranch} @ ${snap.sourceCommit.slice(0, 7)}`
      : snap.sourceCommit
        ? snap.sourceCommit.slice(0, 7)
        : "",
    snap.sizeBytes ? formatBytes(snap.sizeBytes) : "",
  ].filter(Boolean);

  switch (snap.status) {
    case "queued":
    case "building": {
      const started = snap.buildStartedAt ? Date.parse(snap.buildStartedAt) : NaN;
      return (
        <span className="inline-flex min-w-0 flex-wrap items-center gap-x-1.5">
          <TextShimmer tone="secondary" className="shrink-0">
            {snap.status === "queued" ? "Queued…" : "Building…"}
          </TextShimmer>
          {Number.isFinite(started) && (
            <span className="shrink-0 tabular-nums text-muted-foreground-1">
              <DurationRoll ms={Math.max(0, now - started)} />
            </span>
          )}
          <DotGridLoader size={9} label="Building" className="shrink-0 text-muted-foreground-1" />
          {snap.hasSnapshot && <span className="text-muted-foreground-3">(previous snapshot still used)</span>}
        </span>
      );
    }
    case "failed":
      return (
        <span className="inline-flex min-w-0 items-center gap-1.5">
          <span aria-hidden className="size-1.5 shrink-0 rounded-full bg-destructive/60" />
          <span className="text-foreground/85">Last rebuild failed</span>
          <span className="truncate">
            {snap.hasSnapshot && snap.snapshotAt
              ? `· using snapshot from ${formatRelativeTimeAgo(snap.snapshotAt)}`
              : "· sandboxes set up from scratch"}
          </span>
        </span>
      );
    case "ready":
      return (
        <span className="inline-flex min-w-0 items-center gap-1.5">
          <span className="truncate">
            {[`Updated ${formatRelativeTimeAgo(snap.snapshotAt)}`, ...source].join(" · ")}
          </span>
          {snap.stale && <span className="shrink-0 text-muted-foreground-3">· rebuilds on next thread</span>}
        </span>
      );
    case "none":
    default:
      return <span>None yet · built on the first cloud thread</span>;
  }
}

/** The last build's log only (no history), with the error on top when it failed. */
function SnapshotLogSheet({
  projectId,
  snap,
  open,
  onOpenChange,
}: {
  projectId: string;
  snap: CloudProjectSnapshot;
  open: boolean;
  onOpenChange: (open: boolean) => void;
}): React.JSX.Element {
  const building = snap.status === "building" || snap.status === "queued";
  const logQuery = useProjectCloudSnapshotLog(projectId, {
    enabled: open,
    refetchInterval: open && building ? 3_000 : false,
  });
  const log = logQuery.data || snap.logTail || "";
  const ref = React.useRef<HTMLPreElement>(null);
  React.useLayoutEffect(() => {
    const el = ref.current;
    if (!el || !building) return;
    if (el.scrollHeight - el.scrollTop - el.clientHeight < 48) el.scrollTop = el.scrollHeight;
  }, [log, building]);
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent
        data-slot="cloud-snapshot-log"
        className="flat-overlay flex h-[min(560px,calc(100dvh-4rem))] flex-col gap-0 overflow-hidden p-0 sm:max-w-[720px]"
      >
        <div className="flex min-h-11 shrink-0 flex-col justify-center gap-0.5 border-b-[0.5px] border-border-1 py-2 pr-12 pl-4">
          <DialogTitle className="text-label font-medium text-foreground">Cloud snapshot log</DialogTitle>
          <DialogDescription className="text-caption text-muted-foreground-2">
            {building
              ? "The build running now"
              : snap.buildFinishedAt
                ? `Last build, ${formatRelativeTimeAgo(snap.buildFinishedAt)}`
                : "Last build"}
            {snap.serviceName ? ` · ${snap.serviceName}` : ""}
          </DialogDescription>
        </div>
        {snap.status === "failed" && snap.error && (
          <div className="flex items-start gap-2 border-b-[0.5px] border-border-1 px-4 py-2 text-caption">
            <span aria-hidden className="mt-[6px] size-1.5 shrink-0 rounded-full bg-destructive/60" />
            <span className="text-muted-foreground-1">{snap.error}</span>
          </div>
        )}
        {logQuery.isLoading && !log ? (
          <div className="flex flex-col gap-1.5 px-4 py-3">
            {Array.from({ length: 8 }, (_, i) => (
              <Skeleton key={i} className="h-3 rounded-[3px]" style={{ width: `${35 + ((i * 29) % 60)}%` }} />
            ))}
          </div>
        ) : (
          <pre
            ref={ref}
            className={cn(
              "min-h-0 flex-1 overflow-auto bg-section/40 px-4 py-2 text-[11.5px] leading-[18px] whitespace-pre-wrap text-muted-foreground-1",
            )}
            style={{ fontFamily: "var(--font-terminal)" }}
          >
            {log || (building ? "Waiting for output…" : "No log output.")}
          </pre>
        )}
      </DialogContent>
    </Dialog>
  );
}
