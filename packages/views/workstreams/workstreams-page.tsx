import * as React from "react";
import { Layers, Plus } from "lucide-react";
import { useWorkstreams, type WorkstreamCard } from "@ton618/core";
import { Button, DotGridLoader, LarkLogo, Skeleton, TextShimmer, cn } from "@ton618/ui";
import { PersonAvatar } from "../automations/person-avatar";
import { CaptainAvatar } from "../captains/captain-avatar";
import { formatRelativeTime, getThreadStatusMeta } from "../common/format";
import { AppLink, workstreamRoutePath } from "../navigation";
import { HeaderIconButton, TopBar } from "../shell/topbar";
import { openNewWorkstreamDialog } from "./workstream-dialog-store";
import { WorkstreamsLarkBlock } from "./workstreams-lark-block";

/** A Fleet-like top-level index of every active workstream in the workspace. */
export function WorkstreamsPage(): React.JSX.Element {
  const query = useWorkstreams();
  const rows = React.useMemo(() => {
    const workstreams = [...(query.data ?? [])].filter(
      (workstream) => !workstream.archived,
    );
    return workstreams.sort((a, b) => {
      if (Boolean(a.pinned) !== Boolean(b.pinned)) return a.pinned ? -1 : 1;
      return Date.parse(a.createdAt) - Date.parse(b.createdAt);
    });
  }, [query.data]);

  const working = rows.filter(
    (workstream) => workstream.status === "running",
  ).length;
  const needsYou = rows.filter((workstream) => workstream.needsYou).length;

  return (
    <div className="flex h-full min-h-0 flex-col">
      <TopBar
        title="Workstreams"
        actions={
          <HeaderIconButton label="New workstream" onClick={openNewWorkstreamDialog}>
            <Plus aria-hidden="true" />
          </HeaderIconButton>
        }
      />
      <div className="min-h-0 flex-1 overflow-y-auto px-4 py-5 sm:px-6 sm:py-6">
        <div className="mx-auto flex w-full max-w-4xl flex-col gap-5">
          <div className="flex min-h-4 items-center justify-end gap-2 text-micro text-muted-foreground-2 tabular-nums">
            {query.isPending ? (
              <Skeleton
                data-slot="workstreams-count-skeleton"
                className="h-3.5 w-24 rounded-[3px]"
              />
            ) : rows.length > 0 ? (
              <>
                <span>
                  {rows.length} {rows.length === 1 ? "workstream" : "workstreams"}
                </span>
                {working > 0 && <span>· {working} working</span>}
                {needsYou > 0 && (
                  <span className="font-medium text-foreground">
                    · {needsYou} need you
                  </span>
                )}
              </>
            ) : null}
          </div>

          {query.isPending ? (
            <section
              data-slot="workstreams-loading-panel"
              className="overflow-hidden rounded-(--radius-panel) border-[0.5px] border-card-hairline bg-card shadow-card"
              aria-label="Loading workstreams"
            >
              {[0, 1, 2].map((index) => (
                <WorkstreamRowSkeleton key={index} />
              ))}
            </section>
          ) : rows.length === 0 ? (
            <EmptyWorkstreams />
          ) : (
            <section
              className="overflow-hidden rounded-(--radius-panel) border-[0.5px] border-card-hairline bg-card shadow-card"
              aria-label="All workstreams"
            >
              {rows.map((workstream) => (
                <WorkstreamListRow
                  key={workstream.id}
                  workstream={workstream}
                />
              ))}
            </section>
          )}

          {/* Lower on the Workstreams page: workspace-level Lark bot for all workstreams (TON-242) */}
          <div className="pt-2">
            <WorkstreamsLarkBlock workstreams={rows} />
          </div>
        </div>
      </div>
    </div>
  );
}

function WorkstreamListRow({
  workstream,
}: {
  workstream: WorkstreamCard;
}): React.JSX.Element {
  const meta = getThreadStatusMeta(workstream.status);
  const name = workstream.title || "Untitled workstream";
  const owner =
    workstream.members.find((member) => member.owner) ?? workstream.members[0];
  const people = workstream.members.slice(0, 4);
  const extraPeople = Math.max(0, workstream.members.length - people.length);
  const working = workstream.status === "running";

  return (
    <AppLink
      to={workstreamRoutePath(workstream.id)}
      data-slot="workstreams-list-row"
      className="group/workstream flex min-w-0 items-center gap-3 border-b-[0.5px] border-border-1 px-4 py-3.5 outline-none transition-colors last:border-b-0 hover:bg-card-hover focus-visible:bg-card-hover focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring/25 sm:px-5"
    >
      <span className="relative shrink-0">
        <CaptainAvatar
          avatar={workstream.captainAvatar}
          name={name}
          seed={workstream.id}
          size={42}
        />
      </span>
      <span className="flex min-w-0 flex-1 flex-col gap-1">
        <span className="flex min-w-0 items-center gap-2">
          {working ? (
            <TextShimmer
              tone="primary"
              className="min-w-0 truncate text-label font-medium"
            >
              {name}
            </TextShimmer>
          ) : (
            <span className="min-w-0 truncate text-label font-medium text-foreground">
              {name}
            </span>
          )}
          {workstream.chat?.externalChatId && (
            <span
              data-slot="workstream-row-lark-mark"
              title={`Bound to Lark group: ${workstream.chat.name || workstream.chat.externalChatId}`}
              className="inline-flex shrink-0 items-center"
            >
              <LarkLogo size={12} aria-hidden="true" />
            </span>
          )}
          {workstream.pinned && (
            <span className="shrink-0 rounded-full bg-secondary px-1.5 py-0.5 text-[10px] font-medium text-muted-foreground-1">
              Pinned
            </span>
          )}
        </span>
        <span className="flex min-w-0 flex-wrap items-center gap-x-1.5 gap-y-1 text-micro text-muted-foreground-2">
          <span className="inline-flex shrink-0 items-center gap-1">
            {meta.tone === "working" ? (
              <DotGridLoader
                size={9}
                label="Working"
                className="text-foreground/70"
              />
            ) : (
              <span
                className={cn(
                  "size-1.5 rounded-full",
                  workstream.needsYou
                    ? "bg-foreground"
                    : "bg-muted-foreground-3",
                )}
              />
            )}
            <span
              className={cn(
                workstream.needsYou && "font-medium text-foreground",
              )}
            >
              {meta.label}
            </span>
          </span>
          <span className="text-muted-foreground-3">·</span>
          <span className="inline-flex min-w-0 items-center gap-1">
            <PersonAvatar url={owner?.avatarUrl} seed={owner?.userId || workstream.id} size={16} />
            <span className="truncate">{owner?.name || "a teammate"}</span>
          </span>
          <span className="text-muted-foreground-3">·</span>
          <span>{workstream.members.length} {workstream.members.length === 1 ? "person" : "people"}</span>
          <span className="text-muted-foreground-3">·</span>
          <span className="tabular-nums">{formatRelativeTime(workstream.lastActivityAt)}</span>
          {workstream.needsYou && <span className="font-medium text-foreground">· Needs you</span>}
        </span>
      </span>
      <span className="flex shrink-0 items-center gap-2">
        <span
          className="flex items-center pl-2"
          aria-label={`${workstream.members.length} people`}
        >
          {people.map((member, index) => (
            <PersonAvatar
              key={member.userId}
              url={member.avatarUrl}
              seed={member.userId}
              size={24}
              className={cn(
                "-ml-2 border-2 border-card",
                index === 0 && "ml-0",
              )}
            />
          ))}
          {extraPeople > 0 && (
            <span className="-ml-2 grid size-6 place-items-center rounded-full border-2 border-card bg-secondary text-[10px] font-medium text-muted-foreground-1">
              +{extraPeople}
            </span>
          )}
        </span>
      </span>
    </AppLink>
  );
}

function WorkstreamRowSkeleton(): React.JSX.Element {
  return (
    <div
      data-slot="workstreams-row-skeleton"
      aria-hidden="true"
      className="flex min-w-0 items-center gap-3 border-b-[0.5px] border-border-1 px-4 py-3.5 last:border-b-0 sm:px-5"
    >
      <Skeleton className="size-[42px] shrink-0 rounded-[var(--radius-card)]" />
      <span className="flex min-w-0 flex-1 flex-col gap-1">
        <span className="flex h-5 items-center">
          <Skeleton className="h-3.5 w-40 rounded-[3px]" />
        </span>
        <span className="flex h-4 items-center">
          <Skeleton className="h-3 w-56 rounded-[3px]" />
        </span>
      </span>
      <span className="flex shrink-0 items-center pl-2">
        <Skeleton className="size-6 rounded-full border-2 border-card" />
        <Skeleton className="-ml-2 size-6 rounded-full border-2 border-card" />
      </span>
    </div>
  );
}

function EmptyWorkstreams(): React.JSX.Element {
  return (
    <div className="flex flex-col items-center justify-center rounded-(--radius-panel) border-[0.5px] border-dashed border-border-2 bg-card px-6 py-14 text-center">
      <Layers className="size-4 text-muted-foreground-3" aria-hidden="true" />
      <p className="mt-2.5 text-caption text-muted-foreground-2">
        No workstreams yet. Create a shared captain for your team.
      </p>
      <Button
        variant="outline"
        size="sm"
        className="mt-3.5"
        onClick={openNewWorkstreamDialog}
      >
        <Plus aria-hidden="true" />
        New workstream
      </Button>
    </div>
  );
}
