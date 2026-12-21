import * as React from "react";
import { Search } from "lucide-react";
import {
  useAdminCloudSandbox,
  useAdminCloudSandboxes,
  type CloudSandbox,
} from "@ton618/core";
import {
  DotGridLoader,
  Input,
  Pressable,
  SettingsCard,
  SettingsSection,
  SideSheet,
  SideSheetBack,
  SideSheetBody,
  SideSheetClose,
  SideSheetHeader,
  Skeleton,
} from "@ton618/ui";
import {
  cloudRunMs,
  cloudServiceLabel,
  formatCloudCost,
  formatCloudRunTime,
  formatCloudStarted,
} from "../cloud/cloud-model";
import { CloudSandboxDetailSkeleton, CloudSandboxDetailView } from "../cloud/cloud-sandbox-detail";
import { CloudStateLabel } from "../cloud/cloud-state";
import { useThreadLayout } from "../thread/use-thread-layout";
import { useNow } from "./admin-shared";

export function AdminSandboxSearch(): React.JSX.Element {
  const layout = useThreadLayout();
  const [q, setQ] = React.useState("");
  const [query, setQuery] = React.useState("");
  const [openId, setOpenId] = React.useState<string | null>(null);
  React.useEffect(() => {
    const id = window.setTimeout(() => setQuery(q.trim()), 250);
    return () => window.clearTimeout(id);
  }, [q]);
  const list = useAdminCloudSandboxes({ q: query || undefined, limit: 50 });
  const rows = list.data?.sandboxes ?? [];
  const now = useNow(1000, rows.some((r) => r.state === "running"));

  return (
    <SettingsSection
      title="Sandboxes"
      description="Every workspace. Search by request ID, sandbox ID, thread or workspace."
    >
      <div ref={layout.containerRef} className="flex flex-col gap-2">
        <label className="flex h-8 items-center gap-2 rounded-[var(--radius-button)] border-[0.5px] border-border-2 bg-field-bg px-2.5 text-caption focus-within:border-border-3">
          <Search className="size-3.5 shrink-0 text-muted-foreground-3" />
          <Input
            value={q}
            onChange={(e) => setQ(e.target.value)}
            placeholder="req_…, sbx_…, TH-123, workspace"
            aria-label="Search sandboxes"
            className="h-full min-w-0 flex-1 rounded-none border-0 bg-transparent px-0 py-0 font-mono text-caption text-foreground shadow-none outline-none placeholder:font-sans placeholder:text-muted-foreground-3 focus-visible:border-0 focus-visible:shadow-none focus-visible:ring-0"
          />
          {list.isFetching && <DotGridLoader size={9} label="Searching" className="text-muted-foreground-2" />}
        </label>
        <SettingsCard>
          {list.isLoading ? (
            Array.from({ length: 4 }, (_, i) => <AdminSandboxRowSkeleton key={i} />)
          ) : rows.length === 0 ? (
            <p className="px-4 py-5 text-center text-caption text-muted-foreground-2">
              {query ? "No sandbox matches." : "No sandboxes yet."}
            </p>
          ) : (
            rows.map((sb) => <AdminSandboxRow key={sb.id} sandbox={sb} now={now} onOpen={() => setOpenId(sb.id)} />)
          )}
        </SettingsCard>
      </div>
      {openId && <AdminSandboxSheet id={openId} onClose={() => setOpenId(null)} presentation={layout.mode} now={now} />}
    </SettingsSection>
  );
}

function AdminSandboxRow({
  sandbox: sb,
  now,
  onOpen,
}: {
  sandbox: CloudSandbox;
  now: number;
  onOpen: () => void;
}): React.JSX.Element {
  return (
    <Pressable
      type="button"
      onClick={onOpen}
      data-slot="admin-cloud-sandbox-row"
      className="grid h-10 w-full cursor-pointer grid-cols-[96px_minmax(0,1fr)_88px] items-center gap-3 px-4 text-left text-caption outline-none transition-colors duration-100 hover:bg-row-hover focus-visible:bg-row-active focus-visible:ring-0 md:grid-cols-[96px_minmax(0,1fr)_140px_120px_72px_64px_minmax(0,180px)]"
    >
      <CloudStateLabel sandbox={sb} />
      <span className="flex min-w-0 items-center gap-1.5">
        {sb.thread?.code && <span className="shrink-0 font-mono text-micro text-muted-foreground-2">{sb.thread.code}</span>}
        <span className="min-w-0 truncate text-foreground/90">
          {sb.kind === "prebuild" ? `Snapshot build${sb.projectName ? ` · ${sb.projectName}` : ""}` : sb.thread?.title || "—"}
        </span>
      </span>
      <span className="truncate text-muted-foreground-2 max-md:hidden">{sb.workspaceId ?? "—"}</span>
      <span className="truncate text-muted-foreground-2 max-md:hidden">{cloudServiceLabel(sb)}</span>
      <span className="text-right text-muted-foreground-1 tabular-nums max-md:hidden">{formatCloudRunTime(cloudRunMs(sb, now))}</span>
      <span className="text-right text-muted-foreground-1 tabular-nums max-md:hidden">{formatCloudCost(sb.costMicros)}</span>
      <span className="min-w-0 truncate text-right font-mono text-micro text-muted-foreground-2 md:text-left" title={sb.requestId}>
        {sb.requestId || formatCloudStarted(sb.requestedAt, now)}
      </span>
    </Pressable>
  );
}

function AdminSandboxRowSkeleton(): React.JSX.Element {
  return (
    <div aria-hidden className="flex h-10 items-center gap-3 px-4">
      <Skeleton className="h-3 w-16 rounded-[3px]" />
      <Skeleton className="h-3 w-48 rounded-[3px]" />
      <span className="flex-1" />
      <Skeleton className="h-3 w-24 rounded-[3px]" />
    </div>
  );
}

function AdminSandboxSheet({
  id,
  onClose,
  presentation,
  now,
}: {
  id: string;
  onClose: () => void;
  presentation: "docked" | "overlay" | "fullscreen";
  now: number;
}): React.JSX.Element {
  const q = useAdminCloudSandbox(id);
  return (
    <SideSheet label="Sandbox" onClose={onClose} presentation={presentation === "docked" ? "overlay" : presentation} defaultWidth={520}>
      {q.data ? (
        <CloudSandboxDetailView detail={q.data} now={now} />
      ) : q.isError ? (
        <>
          <SideSheetHeader className="items-center">
            <SideSheetBack />
            <span className="flex-1 text-label font-medium">Sandbox not found</span>
            <SideSheetClose />
          </SideSheetHeader>
          <SideSheetBody>
            <p className="py-10 text-center text-caption text-muted-foreground-2">{q.error?.message}</p>
          </SideSheetBody>
        </>
      ) : (
        <CloudSandboxDetailSkeleton />
      )}
    </SideSheet>
  );
}
