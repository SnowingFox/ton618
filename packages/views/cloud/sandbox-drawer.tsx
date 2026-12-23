import * as React from "react";
import { ChevronDown } from "lucide-react";
import { useAuthMe, useCloudConfig, useCloudSandbox, useInfiniteCloudSandboxes, type CloudSandbox, type CloudSandboxStateFilter } from "@ton618/core";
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
  SideSheetBack,
  SideSheetBody,
  SideSheetClose,
  SideSheetHeader,
  Skeleton,
} from "@ton618/ui";
import { SettingsDrawerFrame } from "../common/settings-drawer";
import { useNow } from "../machines/use-live-ui";
import { cloudRecordState, cloudRunMs, cloudSizeLabel, cloudStateMeta, formatCloudRunTime, formatCloudStarted, isCloudSandboxTicking } from "./cloud-model";
import { CloudSandboxDetailSkeleton, CloudSandboxDetailView } from "./cloud-sandbox-detail";
import { CloudStateMark } from "./cloud-state";

/** The sandboxes that ran: the list, and one of them in the same drawer. */
export function SandboxDrawer({ sandboxId, onOpen, onClose }: {
  /** Null: the list. */
  sandboxId: string | null;
  onOpen: (id: string | null) => void;
  onClose: () => void;
}): React.JSX.Element {
  return (
    <SettingsDrawerFrame label={sandboxId ? "Sandbox details" : "Sandbox history"} onClose={onClose}>
      {sandboxId ? <SandboxDetails key={sandboxId} id={sandboxId} onBack={() => onOpen(null)} /> : <SandboxList onOpen={onOpen} />}
    </SettingsDrawerFrame>
  );
}

function SandboxDetails({ id, onBack }: { id: string; onBack: () => void }): React.JSX.Element {
  const query = useCloudSandbox(id);
  const now = useNow(1000, true);
  if (query.data) return <CloudSandboxDetailView detail={query.data} now={now} onBack={onBack} />;
  if (!query.isError) return <CloudSandboxDetailSkeleton onBack={onBack} />;
  return (
    <>
      <SideSheetHeader className="items-center">
        <SideSheetBack always aria-label="Back to history" onClick={(e) => { e.preventDefault(); onBack(); }} />
        <span className="min-w-0 flex-1 truncate text-label font-medium text-foreground">Sandbox</span>
        <SideSheetClose />
      </SideSheetHeader>
      <SideSheetBody>
        <Notice form="block" className="py-10" details={[{ label: "Message", value: query.error.message }]} action={<NoticeAction onClick={() => void query.refetch()}>Try again</NoticeAction>}>
          This sandbox couldn't load, or it isn't yours to see.
        </Notice>
      </SideSheetBody>
    </>
  );
}

const FILTERS: readonly { id: string; label: string; states?: CloudSandboxStateFilter[] }[] = [
  { id: "all", label: "All" },
  { id: "running", label: "Running", states: ["requested", "creating", "resuming", "running", "pausing"] },
  { id: "paused", label: "Paused", states: ["paused"] },
  { id: "ended", label: "Ended", states: ["killing", "ended", "failed"] },
];

function SandboxList({ onOpen }: { onOpen: (id: string) => void }): React.JSX.Element {
  const [filterId, setFilterId] = React.useState("all");
  const filter = FILTERS.find((f) => f.id === filterId)!;
  // Without an owner the server gives an admin everybody's.
  const me = useAuthMe().data?.userId;
  const query = useInfiniteCloudSandboxes({ state: filter.states, ownerId: me, limit: 50 }, { enabled: Boolean(me) });
  const sizes = useCloudConfig().data?.sizes;
  const sandboxes = (query.data?.pages ?? []).flatMap((p) => p.sandboxes);
  const now = useNow(1000, sandboxes.some(isCloudSandboxTicking));
  return (
    <>
      <SideSheetHeader className="min-h-14 items-center gap-2.5 px-4 py-2.5">
        <SideSheetBack />
        <span className="min-w-0 flex-1 truncate text-label font-medium text-foreground">History</span>
        <DropdownMenu>
          <DropdownMenuTrigger render={<Button variant="ghost" size="xs" aria-label="Filter by state" className="text-muted-foreground-1" />}>
            {filter.label} <ChevronDown className="size-3 text-muted-foreground-3" />
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end" className="w-36 flat-overlay">
            <DropdownMenuRadioGroup value={filterId} onValueChange={setFilterId}>
              {FILTERS.map((f) => <DropdownMenuRadioItem key={f.id} value={f.id}>{f.label}</DropdownMenuRadioItem>)}
            </DropdownMenuRadioGroup>
          </DropdownMenuContent>
        </DropdownMenu>
        <SideSheetClose />
      </SideSheetHeader>
      <SideSheetBody data-slot="sandbox-history" className="flex flex-col px-2 py-2">
        {query.isPending ? (
          Array.from({ length: 6 }, (_, i) => (
            <div key={i} aria-hidden className="flex h-13 flex-col justify-center gap-1.5 px-2">
              <Skeleton className="h-3.5 w-48" />
              <Skeleton className="h-3 w-32" />
            </div>
          ))
        ) : query.isError && sandboxes.length === 0 ? (
          <Notice form="block" className="py-10" details={[{ label: "Message", value: query.error.message }]} action={<NoticeAction onClick={() => void query.refetch()}>Try again</NoticeAction>}>
            The history couldn't load.
          </Notice>
        ) : sandboxes.length === 0 ? (
          <p className="px-2 py-10 text-center text-caption text-muted-foreground-2">{filter.states ? "No sandboxes in this state." : "No sandbox ran yet."}</p>
        ) : (
          sandboxes.map((sb) => <HistoryRow key={sb.id} sandbox={sb} size={cloudSizeLabel(sb, sizes)} now={now} onOpen={() => onOpen(sb.id)} />)
        )}
        {query.hasNextPage && (
          <Pressable onClick={() => void query.fetchNextPage()} disabled={query.isFetchingNextPage} className="w-fit rounded-md px-2 py-2 text-caption text-muted-foreground-2 hover:text-foreground">
            Show more
          </Pressable>
        )}
      </SideSheetBody>
    </>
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
      className="flex min-h-13 w-full flex-col justify-center gap-0.5 rounded-(--radius-card) px-2 py-1.5 text-left transition-colors hover:bg-section"
    >
      <span className="flex min-w-0 items-center gap-2 text-caption">
        <span className="inline-flex size-3 shrink-0 items-center justify-center"><CloudStateMark meta={meta} size={9} /></span>
        <span className="min-w-0 flex-1 truncate text-foreground">
          {sb.kind === "prebuild" ? `Snapshot of ${sb.projectName || "a project"}` : sb.thread?.title || sb.thread?.code || "Thread deleted"}
        </span>
        <span className="shrink-0 text-muted-foreground-1 tabular-nums">{ran >= 1000 ? formatCloudRunTime(ran) : "—"}</span>
      </span>
      <span className="flex min-w-0 items-center gap-2 pl-5 text-micro text-muted-foreground-3 tabular-nums">
        <span className="min-w-0 flex-1 truncate">{cloudRecordState(sb)} · {formatCloudStarted(since ?? sb.startedAt ?? sb.requestedAt, now)}</span>
        <span className="shrink-0">{size}</span>
      </span>
    </Pressable>
  );
}
