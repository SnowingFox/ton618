import * as React from "react";
import { Plus } from "lucide-react";
import { usePrefetchIssue, type Issue, type Thread } from "@ton618/core";
import { cn } from "@ton618/ui";
import { InlineIssueComposer } from "../issue-composer";
import { isIssueAssignedToCrew, isIssueClosed } from "../issue-model";
import {
  BotAvatar,
  CollapsibleGroup,
  IssueStatusIcon,
  PanelIconButton,
  SectionHeader,
  ThreadChip,
  type BotIdentity,
} from "../issue-primitives";

export function IssueSubIssues({
  issue,
  subIssues,
  bot,
  crew,
  adding,
  onAddingChange,
  onOpenIssue,
}: {
  issue: Issue;
  subIssues: readonly Issue[];
  bot: BotIdentity | null;
  crew: readonly Thread[];
  adding: boolean;
  onAddingChange: (adding: boolean) => void;
  onOpenIssue: (issue: Issue) => void;
}): React.JSX.Element {
  const prefetchIssue = usePrefetchIssue();
  const [open, setOpen] = React.useState(true);
  const closed = subIssues.filter(isIssueClosed).length;
  const crewById = React.useMemo(() => new Map(crew.map((t) => [t.id, t])), [crew]);

  return (
    <section data-slot="issue-sub-issues" className="flex flex-col gap-1">
      <SectionHeader
        label="Sub-issues"
        open={open}
        onToggle={() => setOpen((v) => !v)}
        actions={
          <>
            {subIssues.length > 0 && (
              <span className="px-1 text-caption text-muted-foreground-2 tabular-nums">
                {closed}/{subIssues.length} closed
              </span>
            )}
            <PanelIconButton
              aria-label="Add sub-issue"
              title="Add sub-issue"
              onClick={() => {
                setOpen(true);
                onAddingChange(!adding);
              }}
            >
              <Plus />
            </PanelIconButton>
          </>
        }
      />
      <CollapsibleGroup open={open}>
        <div className="flex flex-col pt-0.5">
          {subIssues.map((sub) => {
            const crewAssigned = isIssueAssignedToCrew(sub);
            const member =
              crewAssigned && sub.assignedThreadId ? crewById.get(sub.assignedThreadId) : undefined;
            const botAssigned = Boolean(bot && sub.assignedThreadId === bot.id);
            return (
              <button
                key={sub.id}
                type="button"
                onMouseEnter={() => prefetchIssue(sub.id)}
                onFocus={() => prefetchIssue(sub.id)}
                onClick={() => onOpenIssue(sub)}
                className="group/sub flex h-8 w-full cursor-pointer items-center gap-2 rounded-md px-1.5 text-left outline-none transition-colors hover:bg-secondary/50 focus-visible:bg-secondary/50"
              >
                <IssueStatusIcon status={sub.status} size={13} />
                <span className="shrink-0 font-mono text-[11px] text-muted-foreground-2 tabular-nums">
                  {sub.code}
                </span>
                <span
                  className={cn(
                    "min-w-0 flex-1 truncate text-label",
                    isIssueClosed(sub) ? "text-muted-foreground-2" : "text-foreground/90",
                  )}
                >
                  {sub.title}
                </span>
                {crewAssigned ? (
                  <span className="flex min-w-0 shrink items-center gap-1 text-caption text-muted-foreground-2">
                    <ThreadChip code={member?.code} title={member?.title} size={14} />
                    <span className="max-w-[7rem] truncate">
                      {member?.code ?? member?.title ?? "Crew"}
                    </span>
                  </span>
                ) : botAssigned && bot ? (
                  <span className="flex min-w-0 shrink items-center gap-1 text-caption text-muted-foreground-2">
                    <BotAvatar bot={bot} size={14} />
                    <span className="max-w-[7rem] truncate">{bot.name}</span>
                  </span>
                ) : (
                  <span className="shrink-0 text-caption text-muted-foreground-3">
                    No assignee
                  </span>
                )}
              </button>
            );
          })}
          {subIssues.length === 0 && !adding && (
            <button
              type="button"
              onClick={() => onAddingChange(true)}
              className="w-fit cursor-pointer px-1.5 py-1 text-caption text-muted-foreground-3 transition-colors hover:text-muted-foreground-1"
            >
              Add a sub-issue…
            </button>
          )}
          {adding && (
            <div className="pt-1">
              <InlineIssueComposer
                compact
                parentIssue={issue}
                projectId={issue.projectId}
                captainId={issue.captainId ?? bot?.id}
                onCancel={() => onAddingChange(false)}
              />
            </div>
          )}
        </div>
      </CollapsibleGroup>
    </section>
  );
}
