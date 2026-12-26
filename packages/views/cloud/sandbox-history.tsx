import type * as React from "react";
import { ChevronDown } from "lucide-react";
import { useAuthMe, useCloudConfig, useInfiniteCloudSandboxes, type CloudSandbox, type CloudSandboxStateFilter } from "@ton618/core";
import {
  Button,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuTrigger,
  Notice,
  NoticeAction,
  Pressable,
  SettingsCard,
  Skeleton,
} from "@ton618/ui";
import { useNow } from "../machines/use-live-ui";
import { formatRunningTime } from "../settings/usage/usage-model";
import { cloudRecordState, cloudRunMs, cloudSizeLabel, cloudStateMeta, cloudThreadName, formatCloudStarted, isCloudSandboxTicking } from "./cloud-model";
import { CloudStateMark } from "./cloud-state";

export type SandboxFilterId = "all" | "running" | "paused" | "ended";

const FILTERS: readonly { id: SandboxFilterId; label: string; states?: CloudSandboxStateFilter[] }[] = [
  { id: "all", label: "All" },
  { id: "running", label: "Running", states: ["requested", "creating", "resuming", "running", "pausing"] },
  { id: "paused", label: "Paused", states: ["paused"] },
  { id: "ended", label: "Ended", states: ["killing", "ended", "failed"] },
];
const filterOf = (id: SandboxFilterId) => FILTERS.find((f) => f.id === id)!;

export function SandboxStateFilter({ value, onChange }: { value: SandboxFilterId; onChange: (id: SandboxFilterId) => void }): React.JSX.Element {
  return (
    <DropdownMenu>
      <DropdownMenuTrigger render={<Button variant="ghost" size="xs" aria-label="Filter by state" className="text-muted-foreground-1" />}>
        {filterOf(value).label} <ChevronDown className="size-3 text-muted-foreground-3" />
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="w-36 flat-overlay">
        <DropdownMenuRadioGroup value={value} onValueChange={onChange}>
          {FILTERS.map((f) => <DropdownMenuRadioItem key={f.id} value={f.id}>{f.label}</DropdownMenuRadioItem>)}
        </DropdownMenuRadioGroup>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

/** Every sandbox the person had in this workspace, the newest first. */
export function SandboxHistory({ filter: filterId, onOpen }: { filter: SandboxFilterId; onOpen: (id: string) => void }): React.JSX.Element {
  const filter = filterOf(filterId);
  // Without an owner the server gives an admin everybody's.
  const me = useAuthMe().data?.userId;
  const query = useInfiniteCloudSandboxes({ state: filter.states, ownerId: me, limit: 50 }, { enabled: Boolean(me) });
  const sizes = useCloudConfig().data?.sizes;
  const sandboxes = (query.data?.pages ?? []).flatMap((p) => p.sandboxes);
  const now = useNow(1000, sandboxes.some(isCloudSandboxTicking));
  return (
    <SettingsCard data-slot="sandbox-history">
      {query.isPending ? (
        Array.from({ length: 6 }, (_, i) => (
          <div key={i} aria-hidden className="flex h-13 flex-col justify-center gap-1.5 px-4">
            <Skeleton className="h-3.5 w-48" />
            <Skeleton className="h-3 w-32" />
          </div>
        ))
      ) : query.isError && sandboxes.length === 0 ? (
        <Notice form="block" className="py-10" details={[{ label: "Message", value: query.error.message }]} action={<NoticeAction onClick={() => void query.refetch()}>Try again</NoticeAction>}>
          The history couldn't load.
        </Notice>
      ) : sandboxes.length === 0 ? (
        <p className="px-4 py-10 text-center text-caption text-muted-foreground-2">{filter.states ? "No sandboxes in this state." : "No sandbox ran yet."}</p>
      ) : (
        sandboxes.map((sb) => <HistoryRow key={sb.id} sandbox={sb} size={cloudSizeLabel(sb, sizes)} now={now} onOpen={() => onOpen(sb.id)} />)
      )}
      {query.hasNextPage && (
        <Pressable onClick={() => void query.fetchNextPage()} disabled={query.isFetchingNextPage} className="flex min-h-11 w-full items-center px-4 text-label text-muted-foreground-1 transition-colors hover:bg-row-hover hover:text-foreground">
          Show more
        </Pressable>
      )}
    </SettingsCard>
);
}

function HistoryRow({ sandbox: sb, size, now, onOpen }: { sandbox: CloudSandbox; size: string; now: number; onOpen: () => void }): React.JSX.Element {
  const meta = cloudStateMeta(sb);
  // Why it ended is in the details.
  const since = sb.display === "ended" ? sb.endedAt : sb.display === "paused" ? sb.pausedAt : sb.lastRunningAt;
  const ran = cloudRunMs(sb, now);
  return (
    <Pressable
      data-slot="sandbox-history-row"
      onClick={onOpen}
      className="flex min-h-13 w-full flex-col justify-center gap-0.5 px-4 py-1.5 text-left transition-colors hover:bg-row-hover focus-visible:bg-row-hover"
    >
      <span className="flex min-w-0 items-center gap-2 text-caption">
        <span className="inline-flex size-3 shrink-0 items-center justify-center"><CloudStateMark meta={meta} size={9} /></span>
        <span className="min-w-0 flex-1 truncate text-foreground">
          {sb.kind === "prebuild" ? `Snapshot of ${sb.projectName || "a project"}` : cloudThreadName(sb)}
        </span>
        <span className="shrink-0 text-muted-foreground-1 tabular-nums">{ran >= 1000 ? formatRunningTime(Math.floor(ran / 1000)) : "—"}</span>
      </span>
      <span className="flex min-w-0 items-center gap-2 pl-5 text-micro text-muted-foreground-3 tabular-nums">
        <span className="min-w-0 flex-1 truncate">{cloudRecordState(sb)} · {formatCloudStarted(since ?? sb.startedAt ?? sb.requestedAt, now)}</span>
        <span className="shrink-0">{size}</span>
      </span>
    </Pressable>
  );
}
