import * as React from "react";
import { ChevronRight, CircleDashed, Cloud, GitPullRequest, Monitor, Pin, Target } from "lucide-react";
import { queryKeys, useCore, useUpdateIssue, type WorkstreamCard } from "@ton618/core";
import { LarkLogo, cn, toast } from "@ton618/ui";
import { PersonAvatar } from "../automations/person-avatar";
import { CaptainAvatar } from "../captains/captain-avatar";
import { AppLink, workstreamRoutePath } from "../navigation";
import { ISSUE_STATUS_LABEL, isIssueClosed } from "../workspace-panel/issue-model";
import { AgeLabel, IssueStatusIcon, StatusPicker } from "../workspace-panel/issue-primitives";
import { workstreamStatus } from "./workstreams-page-model";

const PILL = "inline-flex h-5 shrink-0 items-center gap-1 rounded-full border-[0.5px] border-border-2 px-1.5 text-micro text-muted-foreground-1 tabular-nums";

function WorkstreamStatus({ row, editable }: { row: WorkstreamCard; editable: boolean }) {
  const update = useUpdateIssue();
  const { queryClient } = useCore();
  const issue = row.issue;
  const status = workstreamStatus(row);
  const icon = <IssueStatusIcon status={status} />;
  if (!issue || !editable) {
    return (
      <span className="inline-flex size-5 shrink-0 items-center justify-center" title={ISSUE_STATUS_LABEL[status]}>
        {icon}
      </span>
    );
  }
  return (
    <StatusPicker
      value={issue.status}
      disabled={update.isPending}
      ariaLabel={`Change status of ${issue.code} · ${ISSUE_STATUS_LABEL[status]}`}
      triggerClassName="inline-flex size-5 shrink-0 cursor-pointer items-center justify-center rounded-sm outline-none hover:bg-card-hover focus-visible:ring-2 focus-visible:ring-ring/25"
      onSelect={(next) => update.mutate({ id: issue.id, patch: { status: next } }, {
        onSuccess: () => void queryClient.invalidateQueries({ queryKey: queryKeys.workstreams.all }),
        onError: (error) => toast.error(error.message || "Could not update status"),
      })}
    >
      {icon}
    </StatusPicker>
  );
}

function People({ row }: { row: WorkstreamCard }) {
  const people = row.members.slice(0, 3);
  const extra = row.members.length - people.length;
  return (
    <span
      className="flex shrink-0 items-center justify-end gap-1 sm:w-[4.5rem]"
      aria-label={`${row.members.length} members`}
      title={row.members.map((member) => member.name).join(", ")}
    >
      <span className="flex items-center [&>*+*]:-ml-1.5">
        {people.map((member) => (
          <PersonAvatar
            key={member.userId}
            url={member.avatarUrl}
            seed={member.userId}
            size={18}
            className="ring-1 ring-panel max-sm:[&:nth-child(n+3)]:hidden"
          />
        ))}
      </span>
      {extra > 0 && (
        <span className="hidden h-[18px] min-w-5 place-items-center rounded-full bg-secondary px-1 text-micro text-muted-foreground-1 tabular-nums sm:grid">
          +{extra}
        </span>
      )}
    </span>
  );
}

export function WorkstreamListRow({ row, people, editable }: {
  row: WorkstreamCard;
  people: boolean;
  editable: boolean;
}): React.JSX.Element {
  const issue = row.issue;
  const counts = issue?.subIssueCounts;
  const status = workstreamStatus(row);
  const title = row.title || "Untitled workstream";
  const age = issue && Date.parse(issue.updatedAt) > Date.parse(row.lastActivityAt || row.createdAt)
    ? issue.updatedAt : row.lastActivityAt || row.createdAt;
  return (
    <div
      data-slot="workstreams-list-row"
      data-issue-code={issue?.code}
      className="group/stream flex h-10 items-center gap-1.5 rounded px-2 transition-colors duration-100 hover:bg-section has-[:focus-visible]:bg-section sm:h-11 sm:gap-2"
    >
      <WorkstreamStatus row={row} editable={editable} />
      {issue && (
        <AppLink
          to={`/issues?pane=issue:${encodeURIComponent(issue.code)}`}
          className="shrink-0 font-mono text-[11px] text-muted-foreground-2 tabular-nums hover:text-foreground hover:underline"
          title={`Open ${issue.code} in Issues`}
        >
          {issue.code}
        </AppLink>
      )}
      <AppLink
        to={workstreamRoutePath(row.id)}
        title={issue?.activeAsk?.question || title}
        aria-label={`Open ${title}`}
        className="flex h-full min-w-0 flex-1 items-center gap-1.5 rounded-sm outline-none focus-visible:ring-2 focus-visible:ring-ring/25"
      >
        <CaptainAvatar avatar={row.captainAvatar} name={title} seed={row.id} size={17} />
        <span className={cn(
          "min-w-0 flex-1 truncate text-label text-foreground/90 group-hover/stream:text-foreground",
          status === "needs_you" && "font-semibold text-foreground",
          isIssueClosed({ status }) && "text-muted-foreground-2",
        )}>
          {title}
        </span>
        {row.pinned && <Pin className="size-3 text-muted-foreground-2" aria-label="Pinned" />}
        {counts && counts.total > 0 && (
          <span className={cn(PILL, "pr-1")} title={`${counts.done} of ${counts.total} sub-issues done`}>
            <CircleDashed className="size-3 max-sm:hidden" aria-hidden="true" />
            <span>{counts.done}/{counts.total}</span>
            <ChevronRight className="size-2.5" aria-hidden="true" />
          </span>
        )}
        {Boolean(row.outcomesCount) && (
          <span className={cn(PILL, counts && "max-sm:hidden")} title="Active Outcomes">
            <Target className="size-3" aria-hidden="true" />
            {row.outcomesCount}
          </span>
        )}
        {Boolean(issue?.prCount) && (
          <span className={cn(PILL, "max-sm:hidden")} title="Pull requests">
            <GitPullRequest className="size-3 text-purple" aria-hidden="true" />
            {issue?.prCount}
          </span>
        )}
        {row.chat?.externalChatId && (
          <span data-slot="workstream-row-lark-mark" title={`Bound to ${row.chat.name || row.chat.externalChatId}`}>
            <LarkLogo size={13} aria-hidden="true" />
          </span>
        )}
        <span className="hidden w-5 shrink-0 justify-center text-muted-foreground-2 sm:flex" title={row.runOn === "cloud" ? "Cloud" : "Device"}>
          {row.runOn === "cloud" ? <Cloud className="size-3.5" /> : <Monitor className="size-3.5" />}
        </span>
        {people && <People row={row} />}
        <AgeLabel iso={age} className="w-[3.5ch] shrink-0" />
      </AppLink>
    </div>
  );
}
