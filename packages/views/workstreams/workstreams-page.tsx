import * as React from "react";
import { Plus } from "lucide-react";
import { useWorkstreams, type WorkstreamCard } from "@ton618/core";
import { Button, DotGridLoader, Skeleton, TextShimmer, cn } from "@ton618/ui";
import { PersonAvatar } from "../automations/person-avatar";
import { CaptainAvatar } from "../captains/captain-avatar";
import { formatRelativeTime, getThreadStatusMeta } from "../common/format";
import { AppLink } from "../navigation";
import { TopBar } from "../shell/topbar";
import { openNewWorkstreamDialog } from "./workstream-dialog-store";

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
          <Button variant="secondary" size="sm" onClick={openNewWorkstreamDialog}>
            <Plus aria-hidden="true" />
            New workstream
          </Button>
        }
      />
      <div className="min-h-0 flex-1 overflow-y-auto px-4 py-5 sm:px-6 sm:py-6">
        <div className="mx-auto flex w-full max-w-4xl flex-col gap-5">
          <header className="flex flex-wrap items-end justify-between gap-3">
            <div>
              <p className="text-micro font-medium uppercase tracking-[0.14em] text-muted-foreground-3">
                Team space
              </p>
              <h1 className="mt-1 text-title-lg font-medium tracking-[-0.02em] text-foreground">
                Shared work, one calm room
              </h1>
              <p className="mt-1 max-w-xl text-caption text-muted-foreground-1">
                Workstreams keep a captain, its people and its activity
                together. Open one to continue the conversation.
              </p>
            </div>
            <div className="flex items-center gap-2 text-micro text-muted-foreground-2">
              <span>
                {rows.length} {rows.length === 1 ? "workstream" : "workstreams"}
              </span>
              {working > 0 && <span>· {working} working</span>}
              {needsYou > 0 && (
                <span className="font-medium text-foreground">
                  · {needsYou} need you
                </span>
              )}
            </div>
          </header>

          {query.isPending ? (
            <div
              className="flex flex-col gap-2.5"
              aria-label="Loading workstreams"
            >
              {[0, 1, 2].map((index) => (
                <WorkstreamRowSkeleton key={index} />
              ))}
            </div>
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
      to={`/bots/${workstream.id}`}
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
        {workstream.needsYou && (
          <span
            title="Needs you"
            className="absolute -top-0.5 -right-0.5 size-2.5 rounded-full bg-foreground ring-2 ring-card"
          />
        )}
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
          <span className="hidden text-muted-foreground-3 sm:inline">·</span>
          <span className="truncate">
            Created by {owner?.name || "a teammate"}
          </span>
        </span>
      </span>
      <span className="hidden shrink-0 items-center gap-2 sm:flex">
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
        <span className="w-20 text-right text-micro text-muted-foreground-3 tabular-nums">
          {formatRelativeTime(workstream.lastActivityAt)}
        </span>
      </span>
    </AppLink>
  );
}

function WorkstreamRowSkeleton(): React.JSX.Element {
  return (
    <div className="flex items-center gap-3 rounded-(--radius-panel) border-[0.5px] border-border-1 bg-card px-4 py-3.5">
      <Skeleton className="size-[42px] rounded-[var(--radius-card)]" />
      <span className="flex min-w-0 flex-1 flex-col gap-2">
        <Skeleton className="h-3.5 w-40 rounded-full" />
        <Skeleton className="h-3 w-56 rounded-full" />
      </span>
      <Skeleton className="hidden h-3 w-20 rounded-full sm:block" />
    </div>
  );
}

function EmptyWorkstreams(): React.JSX.Element {
  return (
    <div className="flex flex-col items-center justify-center rounded-(--radius-panel) border-[0.5px] border-dashed border-border-2 bg-card px-6 py-16 text-center">
      <span className="grid size-10 place-items-center rounded-full bg-secondary text-muted-foreground-1">
        <Plus className="size-4" />
      </span>
      <h2 className="mt-3 text-label font-medium text-foreground">
        Start your first workstream
      </h2>
      <p className="mt-1 max-w-sm text-caption text-muted-foreground-2">
        Give a shared captain a name, a runtime and the people who should be in
        the room.
      </p>
      <Button
        variant="secondary"
        size="sm"
        className="mt-4"
        onClick={openNewWorkstreamDialog}
      >
        <Plus aria-hidden="true" />
        New workstream
      </Button>
    </div>
  );
}
