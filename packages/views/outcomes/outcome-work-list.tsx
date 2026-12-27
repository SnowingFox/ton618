import * as React from "react";
import { Unlink } from "lucide-react";
import type { Outcome, OutcomeIssueLink, OutcomeLink, OutcomeThreadLink, ThreadStatus } from "@ton618/core";
import { Button, CardEmpty, Popover, PopoverContent, PopoverTrigger, Pressable, SectionLabel } from "@ton618/ui";
import { formatRelativeTime } from "../common/format";
import { ThreadEntityChip } from "../entities";
import { IssueStatusIcon } from "../workspace-panel/issue-primitives";
import type { IssueTabRef } from "../workspace-panel/workspace-panel-store";
import { formatUsd } from "./outcome-model";

/** The threads and issues that work for an outcome. onUnlink takes one out that was linked beyond the plan. */
export function OutcomeWorkList({
  outcome,
  onUnlink,
  onNavigateThread,
  onOpenIssue,
}: {
  outcome: Outcome;
  onUnlink?: (link: OutcomeLink) => Promise<boolean>;
  onNavigateThread?: (threadId: string) => void;
  onOpenIssue?: (issue: IssueTabRef) => void;
}): React.JSX.Element {
  const threads = outcome.links.filter((l): l is OutcomeThreadLink => l.kind === "thread");
  const issues = outcome.links.filter((l): l is OutcomeIssueLink => l.kind === "issue");
  // One row with an Unlink gives every row its place, so the columns stay in line.
  const unlinks = Boolean(onUnlink) && threads.some((t) => t.linked);
  return (
    <section className="flex flex-col gap-2">
      <SectionLabel>Threads and issues</SectionLabel>
      {threads.length + issues.length === 0 ? (
        <div className="rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card shadow-card">
          <CardEmpty>Nothing started yet</CardEmpty>
        </div>
      ) : (
        <div className="flex flex-col divide-y-[0.5px] divide-border-1 overflow-hidden rounded-[var(--radius-card)] border-[0.5px] border-card-hairline bg-card shadow-card">
          {threads.map((t) => (
            <div key={t.id} data-slot="outcome-thread-row" className="group flex min-h-10 min-w-0 items-center gap-2 px-2.5 py-1.5">
              <ThreadEntityChip
                variant="reference"
                className="min-w-0 flex-1 px-1.5 py-1 text-label"
                onNavigateThread={onNavigateThread ? (id) => onNavigateThread(id) : undefined}
                thread={{ id: t.id, code: t.code, title: t.title, status: t.status as ThreadStatus }}
              />
              {t.costUsd != null && t.costUsd > 0 && (
                <span className="shrink-0 text-caption text-muted-foreground-3 tabular-nums">{formatUsd(t.costUsd, { cents: true })}</span>
              )}
              <span className="w-14 shrink-0 pr-1.5 text-right text-micro text-muted-foreground-3 tabular-nums">
                {formatRelativeTime(t.lastActivityAt)}
              </span>
              {unlinks && (
                <span className="flex w-[var(--button-height-xs)] shrink-0">
                  {onUnlink && t.linked && (
                    <UnlinkButton name={t.code || t.title || "this thread"} what="Its cost no longer counts for this budget." onConfirm={() => onUnlink(t)} />
                  )}
                </span>
              )}
            </div>
          ))}
          {issues.map((iss) => (
            <div key={iss.id} className="group flex min-w-0 items-center transition-colors duration-100 hover:bg-card-hover">
              <Pressable
                type="button"
                data-slot="outcome-issue-row"
                onClick={() => onOpenIssue?.({ id: iss.id, code: iss.code })}
                className="flex min-h-10 min-w-0 flex-1 cursor-pointer items-center gap-2 px-4 py-2 text-left outline-none focus-visible:bg-card-hover"
              >
                <IssueStatusIcon status={iss.status} size={13} />
                <span className="shrink-0 font-mono text-micro text-muted-foreground-3">{iss.code}</span>
                <span className="min-w-0 flex-1 truncate text-label text-foreground">{iss.title}</span>
              </Pressable>
              {onUnlink && iss.linked && (
                <span className="shrink-0 pr-2.5">
                  <UnlinkButton name={iss.code} what="The issue itself stays as it is." onConfirm={() => onUnlink(iss)} />
                </span>
              )}
            </div>
          ))}
        </div>
      )}
    </section>
  );
}

function UnlinkButton({ name, what, onConfirm }: { name: string; what: string; onConfirm: () => Promise<boolean> }): React.JSX.Element {
  const [open, setOpen] = React.useState(false);
  const [busy, setBusy] = React.useState(false);
  const unlink = async () => {
    setBusy(true);
    const done = await onConfirm();
    setBusy(false);
    if (done) setOpen(false);
  };
  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger
        render={
          <Button
            variant="ghost"
            size="icon-xs"
            aria-label={`Unlink ${name}`}
            className="sm:opacity-0 sm:group-focus-within:opacity-100 sm:group-hover:opacity-100 sm:data-[popup-open]:opacity-100"
          />
        }
      >
        <Unlink />
      </PopoverTrigger>
      <PopoverContent align="end" className="w-64">
        <div className="flex flex-col gap-1">
          <span className="text-label font-medium text-foreground">{`Unlink ${name}?`}</span>
          <span className="text-caption text-muted-foreground-2">{what}</span>
        </div>
        <div className="flex justify-end gap-1.5">
          <Button variant="ghost" size="sm" onClick={() => setOpen(false)}>
            Cancel
          </Button>
          <Button variant="outline" size="sm" disabled={busy} onClick={() => void unlink()}>
            Unlink
          </Button>
        </div>
      </PopoverContent>
    </Popover>
  );
}
