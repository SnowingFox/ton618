import * as React from "react";
import { Check, CornerDownRight, Download } from "lucide-react";
import {
  useCreateIssue,
  useImportGitHubIssues,
  useProjectGitHubIssues,
  type Issue,
  type IssuePriority,
  type IssueStatus,
} from "@ton618/core";
import {
  Textarea,
  Button,
  Input,
  Popover,
  PopoverContent,
  PopoverTrigger,
  Skeleton,
  cn,
  toast,
} from "@ton618/ui";
import { ISSUE_PRIORITY_LABEL, ISSUE_STATUS_LABEL } from "./issue-model";
import {
  IssueStatusIcon,
  PriorityBars,
  PriorityPicker,
  StatusPicker,
} from "./issue-primitives";
import { DeviceOfflineNotice, isDeviceOfflineError } from "../common/device-offline-notice";

/* -------------------------------------------------------------------------- */
/* Inline issue / sub-issue composer                                          */
/* -------------------------------------------------------------------------- */

const COMPOSER_CHIP =
  "inline-flex h-7 cursor-pointer items-center gap-1.5 rounded-md border-[0.5px] border-border-2 bg-card px-2 text-micro font-medium text-foreground/90 outline-none transition-colors hover:border-border-3 hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring/25";

export function InlineIssueComposer({
  projectId,
  captainId,
  parentIssue,
  onCreated,
  onCancel,
  compact = false,
}: {
  projectId?: string;
  captainId?: string;
  parentIssue?: Issue | null;
  onCreated?: (issue: Issue) => void;
  onCancel: () => void;
  /** Title-only composer (sub-issues inside the detail view). */
  compact?: boolean;
}): React.JSX.Element {
  const createIssue = useCreateIssue();
  const [title, setTitle] = React.useState("");
  const [description, setDescription] = React.useState("");
  const [priority, setPriority] = React.useState<IssuePriority>("normal");
  const [status, setStatus] = React.useState<IssueStatus>("todo");

  const handleSubmit = (e?: React.FormEvent) => {
    e?.preventDefault();
    const trimmed = title.trim();
    if (!trimmed || createIssue.isPending) return;
    createIssue.mutate(
      {
        projectId: parentIssue?.projectId ?? projectId,
        captainId: parentIssue?.captainId ?? captainId,
        parentIssueId: parentIssue?.id,
        title: trimmed,
        description: description.trim() || undefined,
        priority,
        status,
      },
      {
        onSuccess: (created) => {
          toast.success(
            parentIssue ? `Created sub-issue ${created.code}` : `Created ${created.code}`,
          );
          setTitle("");
          setDescription("");
          onCreated?.(created);
          if (!compact) onCancel();
        },
        onError: (err) => toast.error(err.message || "Couldn't create issue"),
      },
    );
  };

  const onKeyDown = (e: React.KeyboardEvent) => {
    if (e.key === "Enter" && (e.metaKey || e.ctrlKey)) {
      e.preventDefault();
      handleSubmit();
    }
    if (e.key === "Escape") {
      e.preventDefault();
      onCancel();
    }
  };

  return (
    <form
      onSubmit={handleSubmit}
      data-slot="issue-composer"
      className="flex flex-col gap-2 rounded-lg border-[0.5px] border-border-2 bg-card p-2.5"
    >
      {parentIssue && !compact && (
        <div className="flex items-center gap-1.5 text-[11px] text-muted-foreground-2">
          <CornerDownRight className="size-3 shrink-0" />
          <span>Sub-issue of</span>
          <span className="font-mono text-foreground">{parentIssue.code}</span>
          <span className="truncate">{parentIssue.title}</span>
        </div>
      )}
      <Input
        autoFocus
        value={title}
        onChange={(e) => setTitle(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === "Enter" && !e.nativeEvent.isComposing && compact) {
            e.preventDefault();
            handleSubmit();
            return;
          }
          onKeyDown(e);
        }}
        placeholder={parentIssue ? "Sub-issue title…" : "Issue title…"}
        aria-label={parentIssue ? "Sub-issue title" : "Issue title"}
        className="h-8 text-caption"
      />
      {!compact && (
        <Textarea
          value={description}
          onChange={(e) => setDescription(e.target.value)}
          rows={2}
          placeholder="Description (optional, markdown supported)…"
          onKeyDown={onKeyDown}
          className="w-full resize-none rounded-md border-[0.5px] border-border-1 bg-panel/60 px-2 py-1.5 text-caption text-foreground outline-none placeholder:text-muted-foreground-3 focus-visible:border-border-3"
        />
      )}
      <div className="flex items-center gap-1.5">
        <StatusPicker
          value={status}
          onSelect={setStatus}
          ariaLabel={`Status: ${ISSUE_STATUS_LABEL[status]}`}
          triggerClassName={COMPOSER_CHIP}
        >
          <IssueStatusIcon status={status} size={12} />
          <span>{ISSUE_STATUS_LABEL[status]}</span>
        </StatusPicker>
        <PriorityPicker
          value={priority}
          onSelect={setPriority}
          ariaLabel={`Priority: ${ISSUE_PRIORITY_LABEL[priority]}`}
          triggerClassName={COMPOSER_CHIP}
        >
          <PriorityBars priority={priority} />
          <span>{ISSUE_PRIORITY_LABEL[priority]}</span>
        </PriorityPicker>

        <div className="ml-auto flex items-center gap-1">
          <Button type="button" variant="ghost" size="xs" onClick={onCancel}>
            Cancel
          </Button>
          <Button variant="plate" type="submit" size="xs" disabled={!title.trim() || createIssue.isPending}>
            {createIssue.isPending ? "Creating…" : "Create"}
          </Button>
        </div>
      </div>
    </form>
  );
}

/* -------------------------------------------------------------------------- */
/* GitHub issues import                                                       */
/* -------------------------------------------------------------------------- */

export function GitHubImportPopover({
  projectId,
  captainId,
  triggerClassName,
}: {
  projectId: string;
  captainId?: string;
  triggerClassName?: string;
}): React.JSX.Element {
  const [open, setOpen] = React.useState(false);
  const [selected, setSelected] = React.useState<Set<number>>(new Set());
  const ghQuery = useProjectGitHubIssues(projectId, "open", { enabled: open });
  const importIssues = useImportGitHubIssues();

  const items = ghQuery.data ?? [];

  const toggleNumber = (num: number) => {
    setSelected((prev) => {
      const next = new Set(prev);
      if (next.has(num)) next.delete(num);
      else next.add(num);
      return next;
    });
  };

  const handleImport = () => {
    const numbers = Array.from(selected);
    importIssues.mutate(
      {
        projectId,
        captainId,
        numbers: numbers.length > 0 ? numbers : undefined,
        state: "open",
      },
      {
        onSuccess: (imported) => {
          toast.success(`Imported ${imported.length} issue${imported.length === 1 ? "" : "s"}`);
          setSelected(new Set());
          setOpen(false);
        },
        onError: (err) => toast.error(err.message || "Couldn't import GitHub issues"),
      },
    );
  };

  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger
        render={
          <Button variant="ghost"
            type="button"
            title="Import GitHub issues"
            aria-label="Import GitHub issues"
            className={
              triggerClassName ??
              "inline-flex h-7 shrink-0 cursor-pointer items-center gap-1 rounded-md border-[0.5px] border-border-2 bg-button px-2 text-micro font-medium text-foreground shadow-plate transition-colors hover:bg-button-hover"
            }
          />
        }
      >
        <Download className="size-3" />
        {!triggerClassName && <span className="hidden sm:inline">GitHub</span>}
      </PopoverTrigger>
      <PopoverContent align="end" className="flat-overlay w-[min(21rem,calc(100vw-1.5rem))] gap-0 p-0">
        <div className="flex items-center justify-between border-b-[0.5px] border-border-1 px-3 py-2">
          <span className="text-caption font-medium text-foreground">Import GitHub issues</span>
          <span className="text-micro text-muted-foreground-3 tabular-nums">
            {selected.size > 0 ? `${selected.size} selected` : `${items.length} open`}
          </span>
        </div>

        <div className="max-h-64 overflow-y-auto p-1">
          {ghQuery.isLoading ? (
            <div className="flex flex-col gap-1.5 p-2" aria-hidden="true">
              <Skeleton className="h-7 w-full rounded-md" />
              <Skeleton className="h-7 w-full rounded-md" />
              <Skeleton className="h-7 w-4/5 rounded-md" />
            </div>
          ) : ghQuery.error && isDeviceOfflineError(ghQuery.error) ? (
            <div className="px-2.5 py-3">
              <DeviceOfflineNotice message="Your device is offline, so its issues can't be read." />
            </div>
          ) : ghQuery.error ? (
            <p className="px-2.5 py-3 text-micro text-muted-foreground-2">
              {ghQuery.error.message || "Couldn't fetch GitHub issues for this project."}
            </p>
          ) : items.length === 0 ? (
            <p className="px-2.5 py-3 text-micro text-muted-foreground-2">
              No open GitHub issues found.
            </p>
          ) : (
            items.map((gh) => {
              const checked = selected.has(gh.number);
              return (
                <Button variant="ghost"
                  key={gh.number}
                  type="button"
                  onClick={() => toggleNumber(gh.number)}
                  className={cn(
                    "flex w-full cursor-pointer items-start gap-2 rounded-md px-2 py-1.5 text-left transition-colors hover:bg-secondary",
                    checked && "bg-secondary/75",
                  )}
                >
                  <span
                    className={cn(
                      "mt-0.5 grid size-3.5 shrink-0 place-items-center rounded-[3px] border",
                      checked
                        ? "border-tint bg-tint text-tint-text"
                        : "border-border-2 bg-card",
                    )}
                  >
                    {checked && <Check className="size-2.5" />}
                  </span>
                  <span className="flex min-w-0 flex-1 flex-col gap-0.5">
                    <span className="flex min-w-0 items-center gap-1.5">
                      <span className="shrink-0 font-mono text-[11px] text-muted-foreground-2 tabular-nums">
                        #{gh.number}
                      </span>
                      <span className="min-w-0 flex-1 truncate text-caption text-foreground">
                        {gh.title}
                      </span>
                    </span>
                    {gh.labels && gh.labels.length > 0 && (
                      <span className="flex flex-wrap gap-1">
                        {gh.labels.slice(0, 3).map((lbl) => (
                          <span
                            key={lbl}
                            className="rounded-sm bg-secondary px-1 text-[10px] text-muted-foreground-2"
                          >
                            {lbl}
                          </span>
                        ))}
                      </span>
                    )}
                  </span>
                </Button>
              );
            })
          )}
        </div>

        <div className="flex items-center justify-end gap-1.5 border-t-[0.5px] border-border-1 px-2.5 py-2">
          <Button type="button" variant="ghost" size="xs" onClick={() => setOpen(false)}>
            Cancel
          </Button>
          <Button variant="plate"
            type="button"
            size="xs"
            disabled={importIssues.isPending || items.length === 0}
            onClick={handleImport}
          >
            {importIssues.isPending
              ? "Importing…"
              : selected.size > 0
                ? `Import (${selected.size})`
                : "Import all open"}
          </Button>
        </div>
      </PopoverContent>
    </Popover>
  );
}
