import * as React from "react";
import {
  CalendarDays,
  ChevronDown,
  CircleDashed,
  GitPullRequest,
  ListPlus,
  MessageSquare,
  Plus,
  Tag,
} from "lucide-react";
import {
  useAddIssueLink,
  useUpdateIssue,
  type Issue,
  type Thread,
  type UpdateIssueInput,
} from "@ton618/core";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
  Input,
  Popover,
  PopoverContent,
  cn,
  toast,
} from "@ton618/ui";
import { ThreadLinkChip } from "../../entities/entity-chips";
import {
  ISSUE_PRIORITY_LABEL,
  ISSUE_STATUS_LABEL,
  dueDateValue,
  formatDueDate,
  isIssueAssignedToCrew,
  normalizeIssuePriority,
  parsePullRequestUrl,
  threadOptionLabel,
} from "../issue-model";
import {
  AssigneePicker,
  BotAvatar,
  DuePicker,
  IssueStatusIcon,
  LabelsEditor,
  PriorityBars,
  PriorityPicker,
  StatusPicker,
  ThreadChip,
  type BotIdentity,
} from "../issue-primitives";

export const PROPERTY_CHIP =
  "inline-flex h-7 max-w-full shrink-0 cursor-pointer items-center gap-1.5 rounded-md border-[0.5px] border-border-2 bg-card px-2 text-caption font-medium text-foreground/90 outline-none transition-colors hover:border-border-3 hover:bg-card-hover hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring/25 disabled:cursor-not-allowed disabled:opacity-60";

export function useIssuePatch(issue: Pick<Issue, "id"> | undefined) {
  const updateIssue = useUpdateIssue();
  const patch = React.useCallback(
    (next: UpdateIssueInput, success?: string) => {
      if (!issue) return;
      updateIssue.mutate(
        { id: issue.id, patch: next },
        {
          onSuccess: () => {
            if (success) toast.success(success);
          },
          onError: (err) => toast.error(err.message || "Couldn't update issue"),
        },
      );
    },
    [issue, updateIssue],
  );
  return { patch, pending: updateIssue.isPending };
}

export function IssueProperties({
  issue,
  bot,
  crew,
  crewLoading,
  onAddSubIssue,
  onNavigateThread,
}: {
  issue: Issue;
  bot: BotIdentity | null;
  crew: readonly Thread[];
  crewLoading?: boolean;
  onAddSubIssue: () => void;
  onNavigateThread?: (threadId: string) => void;
}): React.JSX.Element {
  const { patch } = useIssuePatch(issue);
  const priority = normalizeIssuePriority(issue.priority);
  const due = dueDateValue(issue.dueAt);
  const labels = issue.labels ?? [];

  const assignedCrew = isIssueAssignedToCrew(issue)
    ? crew.find((t) => t.id === issue.assignedThreadId)
    : undefined;
  const assignedLink = isIssueAssignedToCrew(issue)
    ? (issue.links ?? []).find((l) => l.kind === "thread" && l.threadId === issue.assignedThreadId)
    : undefined;
  const assignedToBot = Boolean(bot && issue.assignedThreadId === bot.id);
  const assigneeValue = issue.assignedThreadId ?? null;

  const [linkMode, setLinkMode] = React.useState<"pr" | "thread" | null>(null);

  return (
    <div data-slot="issue-properties" className="flex flex-wrap items-center gap-1.5">
      <StatusPicker
        value={issue.status}
        onSelect={(st) => patch({ status: st })}
        ariaLabel={`Status: ${ISSUE_STATUS_LABEL[issue.status]}`}
        triggerClassName={PROPERTY_CHIP}
      >
        <IssueStatusIcon status={issue.status} size={13} />
        <span>{ISSUE_STATUS_LABEL[issue.status] ?? issue.status}</span>
      </StatusPicker>

      <PriorityPicker
        value={priority}
        onSelect={(p) => patch({ priority: p })}
        ariaLabel={`Priority: ${ISSUE_PRIORITY_LABEL[priority]}`}
        triggerClassName={PROPERTY_CHIP}
      >
        <PriorityBars priority={priority} />
        <span>{ISSUE_PRIORITY_LABEL[priority]}</span>
      </PriorityPicker>

      {assignedCrew || assignedLink ? (
        <div
          data-slot="issue-assignee-thread-pill"
          className="inline-flex h-7 max-w-[16rem] shrink-0 items-center gap-0.5 rounded-md border-[0.5px] border-border-2 bg-card pr-1 pl-1.5 transition-colors hover:border-border-3"
        >
          <ThreadLinkChip
            thread={assignedCrew}
            threadId={issue.assignedThreadId ?? undefined}
            codeLabel={assignedCrew?.code ?? assignedLink?.threadCode}
            titleLabel={assignedCrew?.title ?? assignedLink?.threadTitle}
            showTitle
            showLiveStatus={false}
            iconSize={13}
            onNavigateThread={onNavigateThread}
            className="mx-0 min-w-0 flex-1 px-0.5 py-0 text-caption"
          />
          <AssigneePicker
            value={assigneeValue}
            bot={bot}
            crew={crew}
            crewLoading={crewLoading}
            onSelect={(id) => patch({ assignedThreadId: id })}
            ariaLabel="Change assignee"
            triggerClassName="inline-flex size-5 shrink-0 cursor-pointer items-center justify-center rounded-sm text-muted-foreground-2 outline-none transition-colors hover:bg-secondary hover:text-foreground focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-border-3"
          >
            <ChevronDown className="size-3" />
          </AssigneePicker>
        </div>
      ) : (
        <AssigneePicker
          value={assigneeValue}
          bot={bot}
          crew={crew}
          crewLoading={crewLoading}
          onSelect={(id) => patch({ assignedThreadId: id })}
          ariaLabel="Assignee"
          triggerClassName={cn(PROPERTY_CHIP, "max-w-[14rem]")}
        >
          {assignedToBot && bot ? (
            <>
              <BotAvatar bot={bot} size={14} />
              <span className="truncate">{bot.name}</span>
            </>
          ) : (
            <>
              <CircleDashed className="size-3.5 text-muted-foreground-2" />
              <span className="text-muted-foreground-1">Assignee</span>
            </>
          )}
        </AssigneePicker>
      )}

      <DuePicker
        value={due}
        onChange={(next) => patch({ dueAt: next })}
        ariaLabel="Due date"
        triggerClassName={PROPERTY_CHIP}
      >
        <CalendarDays className="size-3.5 text-muted-foreground-2" />
        <span className={cn("tabular-nums", !due && "text-muted-foreground-1")}>
          {due ? formatDueDate(due) : "Due date"}
        </span>
      </DuePicker>

      <LabelsEditor
        labels={labels}
        onChange={(next) => patch({ labels: next })}
        ariaLabel="Labels"
        triggerClassName={cn(PROPERTY_CHIP, "max-w-[14rem]")}
      >
        <Tag className="size-3.5 text-muted-foreground-2" />
        <span className={cn("truncate", labels.length === 0 && "text-muted-foreground-1")}>
          {labels.length === 0 ? "Labels" : labels.join(", ")}
        </span>
      </LabelsEditor>

      <DropdownMenu>
        <DropdownMenuTrigger
          render={
            <button
              type="button"
              aria-label="Add to issue"
              title="Add sub-issue, PR or thread"
              className={cn(PROPERTY_CHIP, "w-7 justify-center px-0")}
            />
          }
        >
          <Plus className="size-3.5" />
        </DropdownMenuTrigger>
        <DropdownMenuContent align="start" className="w-44">
          <DropdownMenuItem onClick={onAddSubIssue} className="text-caption">
            <ListPlus className="size-3.5" />
            Add sub-issue
          </DropdownMenuItem>
          <DropdownMenuItem onClick={() => setLinkMode("pr")} className="text-caption">
            <GitPullRequest className="size-3.5" />
            Link pull request
          </DropdownMenuItem>
          <DropdownMenuItem onClick={() => setLinkMode("thread")} className="text-caption">
            <MessageSquare strokeWidth={1.75} className="size-3.5" />
            Link thread
          </DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>

      <LinkPopover
        issue={issue}
        mode={linkMode}
        crew={crew}
        onClose={() => setLinkMode(null)}
      />
    </div>
  );
}

/** Anchored popover to link a PR (by URL) or a crew thread, opened from the `+` menu. */
function LinkPopover({
  issue,
  mode,
  crew,
  onClose,
}: {
  issue: Issue;
  mode: "pr" | "thread" | null;
  crew: readonly Thread[];
  onClose: () => void;
}): React.JSX.Element {
  const addLink = useAddIssueLink();
  const [value, setValue] = React.useState("");
  const anchorRef = React.useRef<HTMLSpanElement>(null);
  React.useEffect(() => {
    if (mode) setValue("");
  }, [mode]);

  const linkedThreads = new Set(
    (issue.links ?? []).filter((l) => l.kind === "thread").map((l) => l.threadId),
  );
  const q = value.trim().toLowerCase();
  const threadOptions = crew
    .filter((t) => !linkedThreads.has(t.id))
    .filter(
      (t) => !q || (t.title || "").toLowerCase().includes(q) || (t.code || "").toLowerCase().includes(q),
    )
    .slice(0, 30);

  const linkPr = () => {
    const parsed = parsePullRequestUrl(value);
    if (!parsed) {
      toast.error("Paste a GitHub pull request URL");
      return;
    }
    addLink.mutate(
      { issueId: issue.id, input: { kind: "pr", ...parsed } },
      {
        onSuccess: () => {
          toast.success(`Linked ${parsed.repo}#${parsed.prNumber}`);
          onClose();
        },
        onError: (err) => toast.error(err.message || "Couldn't link pull request"),
      },
    );
  };

  const linkThread = (t: Thread) => {
    addLink.mutate(
      { issueId: issue.id, input: { kind: "thread", threadId: t.id } },
      {
        onSuccess: () => {
          toast.success(`Linked ${t.code ?? t.title}`);
          onClose();
        },
        onError: (err) => toast.error(err.message || "Couldn't link thread"),
      },
    );
  };

  return (
    <>
      <span ref={anchorRef} className="inline-block h-7 w-0" aria-hidden="true" />
      <Popover open={mode !== null} onOpenChange={(open) => !open && onClose()}>
        <PopoverContent
          anchor={anchorRef}
          align="start"
          className="w-[min(18rem,calc(100vw-1.5rem))] gap-2 p-2.5"
        >
          {mode === "pr" ? (
            <form
              onSubmit={(e) => {
                e.preventDefault();
                linkPr();
              }}
              className="flex flex-col gap-2"
            >
              <span className="text-caption font-medium text-foreground">Link pull request</span>
              <Input
                autoFocus
                value={value}
                onChange={(e) => setValue(e.target.value)}
                placeholder="https://github.com/org/repo/pull/42"
                className="h-8 font-mono text-micro"
              />
              <button
                type="submit"
                disabled={!value.trim() || addLink.isPending}
                className="inline-flex h-7 cursor-pointer items-center justify-center rounded-md bg-primary px-2 text-micro font-medium text-primary-foreground disabled:cursor-not-allowed disabled:opacity-50"
              >
                {addLink.isPending ? "Linking…" : "Link"}
              </button>
            </form>
          ) : (
            <div className="flex flex-col gap-1.5">
              <span className="text-caption font-medium text-foreground">Link thread</span>
              <Input
                autoFocus
                value={value}
                onChange={(e) => setValue(e.target.value)}
                placeholder="Search crew threads…"
                className="h-8 text-caption"
              />
              <div className="max-h-56 overflow-y-auto">
                {threadOptions.length === 0 ? (
                  <p className="px-1.5 py-2 text-micro text-muted-foreground-3">No crew threads to link</p>
                ) : (
                  threadOptions.map((t) => (
                    <button
                      key={t.id}
                      type="button"
                      disabled={addLink.isPending}
                      onClick={() => linkThread(t)}
                      className="flex w-full cursor-pointer items-center gap-2 rounded-md px-1.5 py-1.5 text-left text-caption text-foreground/90 hover:bg-popover-hover disabled:opacity-60"
                    >
                      <ThreadChip code={t.code} title={t.title} size={14} />
                      <span className="min-w-0 flex-1 truncate">{threadOptionLabel(t)}</span>
                    </button>
                  ))
                )}
              </div>
            </div>
          )}
        </PopoverContent>
      </Popover>
    </>
  );
}
