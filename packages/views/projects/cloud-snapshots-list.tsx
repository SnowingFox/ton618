import * as React from "react";
import { GitBranch } from "lucide-react";
import {
  useCloudSnapshotLog,
  useProjectCloudSnapshots,
  useRebuildCloudSnapshot,
  type CloudSnapshot,
} from "@ton618/core";
import {
  Button,
  Collapse,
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
import { formatBytes, formatUntil, shortRequestId } from "../cloud/cloud-model";
import { CopyableId } from "../cloud/cloud-state";
import { useNow } from "../machines/use-live-ui";
import { useOptionalNavigation } from "../navigation";
import { SetupStepRows } from "../thread/setup-environment-block";
import { normalizeServerSteps } from "../thread/setup-environment-model";

const VISIBLE = 3;

/**
 * Cloud snapshots (TON-204; owner: snapshots are keyed by git, expire after 14 days unused): a
 * short quiet list of the project's primary repo snapshots, default branch first. Each row says
 * branch, commit, when it was updated and last used, a muted "expires in 9d", its status, and
 * has Rebuild and View log. No history: one snapshot per branch, replaced on rebuild.
 */
export function CloudSnapshotsList({
  projectId,
  canRebuild,
}: {
  projectId: string;
  canRebuild: boolean;
}): React.JSX.Element {
  const query = useProjectCloudSnapshots(projectId);
  const data = query.data;
  const snapshots = data?.snapshots ?? [];
  const [showAll, setShowAll] = React.useState(false);
  const [logFor, setLogFor] = React.useState<CloudSnapshot | null>(null);
  const live = snapshots.some((s) => s.status === "building" || s.status === "queued");
  const now = useNow(live ? 1000 : 60_000, true);

  if (query.isLoading) {
    return (
      <div data-slot="cloud-snapshots" data-state="loading">
        <SnapshotRowSkeleton />
        <SnapshotRowSkeleton />
      </div>
    );
  }
  if (query.isError || !data) {
    return (
      <p className="px-4 py-4 text-caption text-muted-foreground-2">
        Couldn't load snapshots. {query.error?.message}
      </p>
    );
  }
  if (!data.supported) {
    return (
      <p data-slot="cloud-snapshots" data-state="unsupported" className="px-4 py-4 text-caption text-muted-foreground-2">
        Snapshots aren't available with this provider; each sandbox sets up from scratch.
      </p>
    );
  }
  if (!data.enabled) {
    return (
      <p data-slot="cloud-snapshots" data-state="off" className="px-4 py-4 text-caption text-muted-foreground-2">
        Off · each sandbox sets up from scratch.
      </p>
    );
  }

  const ordered = [...snapshots].sort((a, b) => Number(b.isDefaultBranch) - Number(a.isDefaultBranch));
  const head = ordered.slice(0, VISIBLE);
  const rest = ordered.slice(VISIBLE);

  return (
    <div data-slot="cloud-snapshots" className="flex flex-col">
      {ordered.length === 0 ? (
        <SnapshotEmptyRow
          projectId={projectId}
          defaultBranch={data.defaultBranch}
          canRebuild={canRebuild}
        />
      ) : (
        <>
          <div className="flex flex-col divide-y-[0.5px] divide-border-1">
            {head.map((s) => (
              <SnapshotRow
                key={s.id}
                projectId={projectId}
                snap={s}
                now={now}
                canRebuild={canRebuild}
                onLog={() => setLogFor(s)}
              />
            ))}
          </div>
          {rest.length > 0 && (
            <>
              <Collapse open={showAll} unmountWhenClosed>
                <div className="flex flex-col divide-y-[0.5px] divide-border-1 border-t-[0.5px] border-border-1">
                  {rest.map((s) => (
                    <SnapshotRow
                      key={s.id}
                      projectId={projectId}
                      snap={s}
                      now={now}
                      canRebuild={canRebuild}
                      onLog={() => setLogFor(s)}
                    />
                  ))}
                </div>
              </Collapse>
              <Button variant="ghost"
                type="button"
                onClick={() => setShowAll((v) => !v)}
                className="flex h-9 w-full cursor-pointer items-center border-t-[0.5px] border-border-1 px-4 text-left text-caption text-muted-foreground-2 outline-none transition-colors hover:bg-row-hover hover:text-foreground focus-visible:bg-row-active"
              >
                {showAll ? "Show less" : `Show all ${ordered.length}`}
              </Button>
            </>
          )}
        </>
      )}
      {logFor && (
        <SnapshotLogSheet
          projectId={projectId}
          snap={snapshots.find((s) => s.id === logFor.id) ?? logFor}
          open
          onOpenChange={(o) => !o && setLogFor(null)}
        />
      )}
    </div>
  );
}

function SnapshotRow({
  projectId,
  snap,
  now,
  canRebuild,
  onLog,
}: {
  projectId: string;
  snap: CloudSnapshot;
  now: number;
  canRebuild: boolean;
  onLog: () => void;
}): React.JSX.Element {
  const rebuild = useRebuildCloudSnapshot();
  const building = snap.status === "building" || snap.status === "queued";
  // A thread's "View" link (?snapshot=<id>) lands here: the row it names is highlighted.
  const nav = useOptionalNavigation();
  const focused = nav?.searchParams.get("snapshot") === snap.id;
  const rowRef = React.useRef<HTMLDivElement>(null);
  React.useEffect(() => {
    if (focused) rowRef.current?.scrollIntoView({ block: "center" });
  }, [focused]);
  const steps = React.useMemo(
    () => normalizeServerSteps(snap.buildSteps ?? [], building ? "running" : snap.status === "failed" ? "error" : "ready"),
    [snap.buildSteps, building, snap.status],
  );
  const doRebuild = () =>
    rebuild.mutate(
      { projectId, branch: snap.isDefaultBranch ? undefined : snap.branch },
      {
        onSuccess: () => toast.success(`Rebuilding the ${snap.branch} snapshot`),
        onError: (e) => toast.error(e.message),
      },
    );
  return (
    <div
      ref={rowRef}
      data-slot="cloud-snapshot-row"
      data-status={snap.status}
      data-branch={snap.branch}
      data-focused={focused ? "true" : undefined}
      className={cn(
        "flex min-h-12 flex-wrap items-center gap-x-3 gap-y-1 px-4 py-2.5",
        focused && "bg-row-active/60",
      )}
    >
      <span className="flex w-40 min-w-0 shrink-0 items-center gap-1.5 text-caption">
        <GitBranch className="size-3.5 shrink-0 text-muted-foreground-3" />
        <span className="min-w-0 truncate font-mono text-[12px] text-foreground">{snap.branch}</span>
        {snap.isDefaultBranch && <span className="shrink-0 text-micro text-muted-foreground-3">default</span>}
      </span>
      <span className="min-w-0 flex-1 text-caption text-muted-foreground-2">
        <SnapshotStatusText snap={snap} now={now} />
      </span>
      <span className="ml-auto flex shrink-0 items-center gap-0.5">
        {(building || snap.status === "failed" || snap.buildFinishedAt) && (
          <Button variant="ghost" size="sm" onClick={onLog}>
            View log
          </Button>
        )}
        {canRebuild && !building && (
          <Button variant="ghost" size="sm" disabled={rebuild.isPending} onClick={doRebuild}>
            {rebuild.isPending && <DotGridLoader size={9} label="Starting build" />}
            {snap.status === "none" || (snap.status === "missing" && !snap.hasSnapshot) ? "Build now" : "Rebuild"}
          </Button>
        )}
      </span>
      {/* While building (TON-209): the build's steps live, in the setup block's row style. */}
      {building && steps.length > 0 && (
        <div data-slot="cloud-snapshot-steps" className="basis-full pt-1 pl-5">
          <SetupStepRows steps={steps} />
        </div>
      )}
    </div>
  );
}

function SnapshotStatusText({ snap, now }: { snap: CloudSnapshot; now: number }): React.JSX.Element {
  const commit = snap.sourceCommit ? snap.sourceCommit.slice(0, 7) : "";
  const meta = [
    commit ? `@ ${commit}` : "",
    snap.sizeBytes ? formatBytes(snap.sizeBytes) : "",
  ].filter(Boolean);
  const expires = snap.expiresAt ? formatUntil(snap.expiresAt, now) : "";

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
            <span className="shrink-0 text-muted-foreground-1 tabular-nums">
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
          <span className="shrink-0 text-foreground/85">Last rebuild failed</span>
          <span className="min-w-0 truncate">
            {snap.hasSnapshot && snap.snapshotAt
              ? `· using the one from ${formatRelativeTimeAgo(snap.snapshotAt)}`
              : "· sandboxes set up from scratch"}
          </span>
        </span>
      );
    case "missing":
      return (
        <span className="inline-flex min-w-0 items-center gap-1.5">
          <span aria-hidden className="size-1.5 shrink-0 rounded-full bg-muted-foreground-3" />
          <span className="min-w-0 truncate">
            Removed by the service{snap.isDefaultBranch ? " · rebuilding on the next cloud thread" : ""}
          </span>
        </span>
      );
    case "ready":
      return (
        <span className="inline-flex min-w-0 flex-wrap items-center gap-x-1.5">
          <span className="shrink-0">Updated {formatRelativeTimeAgo(snap.snapshotAt)}</span>
          {meta.length > 0 && <span className="shrink-0 font-mono text-[11.5px] text-muted-foreground-2">{meta.join(" · ")}</span>}
          {snap.lastUsedAt && <span className="shrink-0">· used {formatRelativeTimeAgo(snap.lastUsedAt)}</span>}
          {expires && <span className="shrink-0 text-muted-foreground-3">· expires {expires}</span>}
        </span>
      );
    case "none":
    default:
      return <span>None yet · built on the first cloud thread</span>;
  }
}

function SnapshotEmptyRow({
  projectId,
  defaultBranch,
  canRebuild,
}: {
  projectId: string;
  defaultBranch?: string;
  canRebuild: boolean;
}): React.JSX.Element {
  const rebuild = useRebuildCloudSnapshot();
  return (
    <div data-slot="cloud-snapshot-row" data-status="none" className="flex min-h-12 items-center gap-3 px-4 py-2.5">
      <span className="flex w-40 min-w-0 shrink-0 items-center gap-1.5 text-caption">
        <GitBranch className="size-3.5 shrink-0 text-muted-foreground-3" />
        <span className="truncate font-mono text-[12px] text-foreground">{defaultBranch || "main"}</span>
      </span>
      <span className="min-w-0 flex-1 text-caption text-muted-foreground-2">None yet · built on the first cloud thread</span>
      {canRebuild && (
        <Button
          variant="ghost"
          size="sm"
          disabled={rebuild.isPending}
          onClick={() =>
            rebuild.mutate(
              { projectId },
              { onSuccess: () => toast.success("Building the Cloud snapshot"), onError: (e) => toast.error(e.message) },
            )
          }
        >
          Build now
        </Button>
      )}
    </div>
  );
}

function SnapshotRowSkeleton(): React.JSX.Element {
  return (
    <div aria-hidden className="flex min-h-12 items-center gap-3 px-4 py-2.5">
      <Skeleton className="h-3.5 w-28 rounded-[3px]" />
      <Skeleton className="h-3.5 w-64 max-w-full rounded-[3px]" />
      <Skeleton className="ml-auto h-7 w-16 rounded-[4px]" />
    </div>
  );
}

/** The last build's log for one branch (no history), with the error on top when it failed. */
function SnapshotLogSheet({
  projectId,
  snap,
  open,
  onOpenChange,
}: {
  projectId: string;
  snap: CloudSnapshot;
  open: boolean;
  onOpenChange: (open: boolean) => void;
}): React.JSX.Element {
  const building = snap.status === "building" || snap.status === "queued";
  const logQuery = useCloudSnapshotLog(projectId, snap.id, {
    enabled: open,
    refetchInterval: open && building ? 3_000 : false,
  });
  const log = logQuery.data ?? "";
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
          <DialogTitle className="text-label font-medium text-foreground">
            Snapshot log · <span className="font-mono text-[12.5px]">{snap.branch}</span>
          </DialogTitle>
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
            <span className="min-w-0 flex-1 text-muted-foreground-1">{snap.error}</span>
          </div>
        )}
        {(snap.buildSteps?.length ?? 0) > 0 && (
          <div data-slot="cloud-snapshot-log-steps" className="flex max-h-[45%] shrink-0 flex-col gap-1 overflow-auto border-b-[0.5px] border-border-1 px-4 py-2.5">
            <SetupStepRows
              steps={normalizeServerSteps(snap.buildSteps ?? [], building ? "running" : snap.status === "failed" ? "error" : "ready")}
            />
            {snap.buildRequestId && (
              <span className="inline-flex items-center gap-1 pt-1 text-caption text-muted-foreground-2">
                <span>Request ID</span>
                <CopyableId value={snap.buildRequestId} display={shortRequestId(snap.buildRequestId)} label="Request ID" iconAlways className="text-[12px]" />
              </span>
            )}
          </div>
        )}
        {logQuery.isLoading ? (
          <div className="flex flex-col gap-1.5 px-4 py-3">
            {Array.from({ length: 8 }, (_, i) => (
              <Skeleton key={i} className="h-3 rounded-[3px]" style={{ width: `${35 + ((i * 29) % 60)}%` }} />
            ))}
          </div>
        ) : (
          <pre
            ref={ref}
            className="min-h-0 flex-1 overflow-auto bg-section/40 px-4 py-2 text-[11.5px] leading-[18px] whitespace-pre-wrap text-muted-foreground-1"
            style={{ fontFamily: "var(--font-terminal)" }}
          >
            {log || (building ? "Waiting for output…" : "No log output.")}
          </pre>
        )}
      </DialogContent>
    </Dialog>
  );
}
