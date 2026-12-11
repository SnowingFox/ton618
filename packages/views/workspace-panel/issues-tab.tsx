import * as React from "react";
import {
  ArrowLeft,
  Check,
  CheckCircle2,
  ChevronRight,
  Circle,
  CircleDot,
  CornerDownRight,
  Download,
  ExternalLink,
  Eye,
  GitPullRequest,
  MessageSquare,
  Pencil,
  Play,
  Plus,
  Search,
  Send,
  Trash2,
  X,
  XCircle,
} from "lucide-react";
import {
  useAddIssueComment,
  useCreateIssue,
  useCreateThread,
  useDeleteIssue,
  useImportGitHubIssues,
  useIssue,
  useIssues,
  usePlatform,
  useProjectGitHubIssues,
  useRemoveIssueLink,
  useUpdateIssue,
  type EffortLevel,
  type Issue,
  type IssuePriority,
  type IssueStatus,
  type Thread,
} from "@ton618/core";
import {
  Button,
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
  Input,
  Markdown,
  Popover,
  PopoverContent,
  PopoverTrigger,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  Skeleton,
  Textarea,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  cn,
  toast,
} from "@ton618/ui";
import { formatRelativeTime } from "../common/format";
import { AppLink, useNavigation } from "../navigation";
import { crewRunsOnCloud } from "../machines/sandbox-model";

export interface IssuesTabProps {
  threadId: string;
  thread?: Thread;
  isBot: boolean;
  focusedIssueId?: string | null;
  onFocusIssue: (issueIdOrCode: string | null) => void;
  onNavigateThread?: (threadId: string) => void;
  className?: string;
}

type StatusFilter = "active" | "all" | "todo" | "in_progress" | "in_review" | "done";

const STATUS_FILTER_PILLS: ReadonlyArray<{ id: StatusFilter; label: string }> = [
  { id: "active", label: "Active" },
  { id: "all", label: "All" },
  { id: "todo", label: "Todo" },
  { id: "in_progress", label: "In progress" },
  { id: "in_review", label: "In review" },
  { id: "done", label: "Done" },
];

const STATUS_ORDER: readonly IssueStatus[] = [
  "in_progress",
  "in_review",
  "todo",
  "done",
  "cancelled",
];

const STATUS_META: Record<
  IssueStatus,
  {
    label: string;
    iconClass: string;
    Icon: React.ComponentType<{ className?: string }>;
  }
> = {
  todo: {
    label: "Todo",
    iconClass: "text-muted-foreground-2",
    Icon: Circle,
  },
  in_progress: {
    label: "In progress",
    iconClass: "text-foreground",
    Icon: CircleDot,
  },
  in_review: {
    label: "In review",
    iconClass: "text-warning-fg",
    Icon: Eye,
  },
  done: {
    label: "Done",
    iconClass: "text-success",
    Icon: CheckCircle2,
  },
  cancelled: {
    label: "Cancelled",
    iconClass: "text-muted-foreground-3",
    Icon: XCircle,
  },
};

const PRIORITY_META: Record<
  IssuePriority,
  { label: string; className: string }
> = {
  urgent: {
    label: "Urgent",
    className: "border-destructive/35 bg-destructive-soft/50 text-destructive",
  },
  high: {
    label: "High",
    className: "border-warning-fg/30 bg-warning-subtle/60 text-warning-fg",
  },
  medium: {
    label: "Medium",
    className: "border-border-2 bg-secondary text-muted-foreground-1",
  },
  low: {
    label: "Low",
    className: "border-border-1 bg-transparent text-muted-foreground-2",
  },
  none: {
    label: "None",
    className: "border-border-1 bg-transparent text-muted-foreground-3",
  },
};

function StatusSwitcher({
  status,
  disabled,
  onSelect,
}: {
  status: IssueStatus;
  disabled?: boolean;
  onSelect: (next: IssueStatus) => void;
}): React.JSX.Element {
  const { Icon, iconClass, label } = STATUS_META[status] ?? STATUS_META.todo;
  return (
    <DropdownMenu>
      <DropdownMenuTrigger
        render={
          <button
            type="button"
            disabled={disabled}
            aria-label={`Status: ${label}`}
            title={`Status: ${label}`}
            onClick={(e) => e.stopPropagation()}
            className="inline-flex size-5 shrink-0 cursor-pointer items-center justify-center rounded-sm outline-none transition-colors hover:bg-secondary disabled:opacity-50"
          />
        }
      >
        <Icon className={cn("size-3.5", iconClass)} />
      </DropdownMenuTrigger>
      <DropdownMenuContent align="start" className="w-36">
        {STATUS_ORDER.map((st) => {
          const m = STATUS_META[st];
          const StIcon = m.Icon;
          return (
            <DropdownMenuItem
              key={st}
              onClick={() => {
                if (st !== status) onSelect(st);
              }}
            >
              <StIcon className={cn("size-3.5", m.iconClass)} />
              <span>{m.label}</span>
              {st === status && <Check className="ml-auto size-3 text-muted-foreground-2" />}
            </DropdownMenuItem>
          );
        })}
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

function PriorityBadge({ priority }: { priority: IssuePriority }): React.JSX.Element | null {
  if (!priority || priority === "none") return null;
  const meta = PRIORITY_META[priority] ?? PRIORITY_META.none;
  return (
    <span
      className={cn(
        "shrink-0 rounded-[4px] border-[0.5px] px-1 py-px text-[10px] leading-[14px] font-medium",
        meta.className,
      )}
    >
      {meta.label}
    </span>
  );
}

/* -------------------------------------------------------------------------- */
/* GitHub Issues Import Popover                                               */
/* -------------------------------------------------------------------------- */

function GitHubImportPopover({
  projectId,
  captainId,
}: {
  projectId: string;
  captainId?: string;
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
          toast.success(
            `Imported ${imported.length} issue${imported.length === 1 ? "" : "s"}`,
          );
          setSelected(new Set());
          setOpen(false);
        },
        onError: (err) =>
          toast.error(err.message || "Couldn't import GitHub issues"),
      },
    );
  };

  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger
        render={
          <button
            type="button"
            title="Import GitHub issues"
            aria-label="Import GitHub issues"
            className="inline-flex h-7 shrink-0 cursor-pointer items-center gap-1 rounded-md border-[0.5px] border-border-2 bg-button px-2 text-micro font-medium text-foreground shadow-plate transition-colors hover:bg-button-hover"
          />
        }
      >
        <Download className="size-3" />
        <span className="hidden sm:inline">GitHub</span>
      </PopoverTrigger>
      <PopoverContent align="end" className="w-[min(21rem,calc(100vw-1.5rem))] gap-0 p-0">
        <div className="flex items-center justify-between border-b-[0.5px] border-border-1 px-3 py-2">
          <span className="text-caption font-medium text-foreground">
            Import GitHub issues
          </span>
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
                <button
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
                        ? "border-primary bg-primary text-primary-foreground"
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
                </button>
              );
            })
          )}
        </div>

        <div className="flex items-center justify-end gap-1.5 border-t-[0.5px] border-border-1 px-2.5 py-2">
          <Button type="button" variant="ghost" size="xs" onClick={() => setOpen(false)}>
            Cancel
          </Button>
          <Button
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

/* -------------------------------------------------------------------------- */
/* Inline Issue / Sub-issue Composer                                          */
/* -------------------------------------------------------------------------- */

function InlineIssueComposer({
  projectId,
  captainId,
  parentIssue,
  onCreated,
  onCancel,
}: {
  projectId?: string;
  captainId?: string;
  parentIssue?: Issue | null;
  onCreated?: (issue: Issue) => void;
  onCancel: () => void;
}): React.JSX.Element {
  const createIssue = useCreateIssue();
  const [title, setTitle] = React.useState("");
  const [description, setDescription] = React.useState("");
  const [priority, setPriority] = React.useState<IssuePriority>("none");
  const [status, setStatus] = React.useState<IssueStatus>("todo");

  const handleSubmit = (e: React.FormEvent) => {
    e.preventDefault();
    const trimmed = title.trim();
    if (!trimmed) return;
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
          onCancel();
        },
        onError: (err) => toast.error(err.message || "Couldn't create issue"),
      },
    );
  };

  return (
    <form
      onSubmit={handleSubmit}
      className="flex flex-col gap-2 rounded-lg border-[0.5px] border-border-2 bg-card p-2.5"
    >
      {parentIssue && (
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
        placeholder={parentIssue ? "Sub-issue title…" : "Issue title…"}
        className="h-8 text-caption"
      />
      <textarea
        value={description}
        onChange={(e) => setDescription(e.target.value)}
        rows={2}
        placeholder="Description (optional, markdown supported)…"
        onKeyDown={(e) => {
          if (e.key === "Enter" && (e.metaKey || e.ctrlKey)) {
            e.preventDefault();
            handleSubmit(e);
          }
          if (e.key === "Escape") {
            e.preventDefault();
            onCancel();
          }
        }}
        className="w-full resize-none rounded-md border-[0.5px] border-border-1 bg-panel/60 px-2 py-1.5 text-caption text-foreground outline-none placeholder:text-muted-foreground-3 focus-visible:border-border-3"
      />
      <div className="flex items-center gap-1.5">
        <Select value={status} onValueChange={(v) => v && setStatus(v as IssueStatus)}>
          <SelectTrigger size="sm" className="h-7 w-[112px] text-micro">
            <SelectValue>{STATUS_META[status].label}</SelectValue>
          </SelectTrigger>
          <SelectContent>
            {STATUS_ORDER.map((st) => (
              <SelectItem key={st} value={st}>
                {STATUS_META[st].label}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>

        <Select
          value={priority}
          onValueChange={(v) => v && setPriority(v as IssuePriority)}
        >
          <SelectTrigger size="sm" className="h-7 w-[96px] text-micro">
            <SelectValue>
              {priority === "none" ? "Priority" : PRIORITY_META[priority].label}
            </SelectValue>
          </SelectTrigger>
          <SelectContent>
            {(["none", "low", "medium", "high", "urgent"] as const).map((p) => (
              <SelectItem key={p} value={p}>
                {PRIORITY_META[p].label}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>

        <div className="ml-auto flex items-center gap-1">
          <Button type="button" variant="ghost" size="xs" onClick={onCancel}>
            Cancel
          </Button>
          <Button
            type="submit"
            size="xs"
            disabled={!title.trim() || createIssue.isPending}
          >
            {createIssue.isPending ? "Creating…" : "Create"}
          </Button>
        </div>
      </div>
    </form>
  );
}

/* -------------------------------------------------------------------------- */
/* Issue Detail View (inline drawer inside Issues tab)                        */
/* -------------------------------------------------------------------------- */

function IssueDetailView({
  issueIdOrCode,
  thread,
  isBot,
  botId,
  onBack,
  onFocusIssue,
  onSpawnCrew,
  spawningIssueId,
  onNavigateThread,
}: {
  issueIdOrCode: string;
  thread?: Thread;
  isBot: boolean;
  botId: string;
  onBack: () => void;
  onFocusIssue: (id: string) => void;
  onSpawnCrew: (issue: Issue) => void;
  spawningIssueId: string | null;
  onNavigateThread?: (threadId: string) => void;
}): React.JSX.Element {
  const platform = usePlatform();
  const detailQuery = useIssue(issueIdOrCode);
  const updateIssue = useUpdateIssue();
  const deleteIssue = useDeleteIssue();
  const removeLink = useRemoveIssueLink();
  const addComment = useAddIssueComment();

  const [editing, setEditing] = React.useState(false);
  const [titleDraft, setTitleDraft] = React.useState("");
  const [descDraft, setDescDraft] = React.useState("");
  const [addingSub, setAddingSub] = React.useState(false);
  const [commentDraft, setCommentDraft] = React.useState("");
  const [confirmDelete, setConfirmDelete] = React.useState(false);

  const detail = detailQuery.data;
  const issue = detail?.issue;

  React.useEffect(() => {
    setEditing(false);
    setAddingSub(false);
    setConfirmDelete(false);
  }, [issueIdOrCode]);

  const startEdit = () => {
    if (!issue) return;
    setTitleDraft(issue.title);
    setDescDraft(issue.description ?? "");
    setEditing(true);
  };

  const saveEdit = () => {
    if (!issue || !titleDraft.trim()) return;
    updateIssue.mutate(
      {
        id: issue.id,
        patch: {
          title: titleDraft.trim(),
          description: descDraft,
        },
      },
      {
        onSuccess: () => {
          setEditing(false);
          toast.success("Issue updated");
        },
        onError: (err) => toast.error(err.message || "Couldn't update issue"),
      },
    );
  };

  const submitComment = (e?: React.FormEvent) => {
    e?.preventDefault();
    if (!issue || !commentDraft.trim()) return;
    addComment.mutate(
      { issueId: issue.id, body: commentDraft.trim() },
      {
        onSuccess: () => setCommentDraft(""),
        onError: (err) => toast.error(err.message || "Couldn't post comment"),
      },
    );
  };

  const handleDelete = () => {
    if (!issue) return;
    deleteIssue.mutate(issue.id, {
      onSuccess: () => {
        toast.success(`Deleted ${issue.code}`);
        onBack();
      },
      onError: (err) => toast.error(err.message || "Couldn't delete issue"),
    });
  };

  if (detailQuery.isLoading || !detail || !issue) {
    return (
      <div className="flex flex-col gap-3 px-3 py-3" aria-hidden="true">
        <div className="flex items-center gap-2">
          <Skeleton className="h-6 w-16 rounded-md" />
          <Skeleton className="h-4 w-20 rounded-[3px]" />
        </div>
        <Skeleton className="h-5 w-4/5 rounded-[3px]" />
        <Skeleton className="h-24 w-full rounded-lg" />
        <Skeleton className="h-16 w-full rounded-lg" />
      </div>
    );
  }

  const threadLinks = detail.links.filter((l) => l.kind === "thread");
  const prLinks = detail.links.filter((l) => l.kind === "pr");
  const subDone = detail.subIssues.filter((s) => s.status === "done").length;

  return (
    <div data-slot="issue-detail-drawer" className="flex flex-col gap-3 px-3 py-3">
      {/* Top action bar */}
      <div className="flex items-center gap-1.5">
        <button
          type="button"
          onClick={onBack}
          className="inline-flex h-6 cursor-pointer items-center gap-1 rounded-md px-1.5 text-micro font-medium text-muted-foreground-1 transition-colors hover:bg-secondary hover:text-foreground"
        >
          <ArrowLeft className="size-3" />
          <span>Issues</span>
        </button>
        <span className="font-mono text-micro text-muted-foreground-2 tabular-nums">
          {issue.code}
        </span>
        <span className="flex-1" />
        {issue.githubIssueUrl && (
          <Tooltip>
            <TooltipTrigger
              render={
                <button
                  type="button"
                  onClick={() => void platform.openExternal(issue.githubIssueUrl!)}
                  aria-label="Open on GitHub"
                  className="inline-flex size-6 cursor-pointer items-center justify-center rounded-md text-muted-foreground-2 hover:bg-secondary hover:text-foreground"
                />
              }
            >
              <ExternalLink className="size-3" />
            </TooltipTrigger>
            <TooltipContent side="bottom">Open on GitHub</TooltipContent>
          </Tooltip>
        )}
        <Button
          type="button"
          variant="outline"
          size="xs"
          disabled={spawningIssueId === issue.id}
          onClick={() => onSpawnCrew(issue)}
        >
          <Play className="size-2.5 fill-current" />
          <span>{spawningIssueId === issue.id ? "Spawning…" : "Spawn crew"}</span>
        </Button>
      </div>

      {/* Title, status, priority */}
      <div className="flex flex-col gap-2 rounded-lg border-[0.5px] border-border-1 bg-card/65 p-3">
        <div className="flex items-center gap-1.5">
          <StatusSwitcher
            status={issue.status}
            disabled={updateIssue.isPending}
            onSelect={(next) =>
              updateIssue.mutate(
                { id: issue.id, patch: { status: next } },
                {
                  onError: (err) => toast.error(err.message || "Update failed"),
                },
              )
            }
          />
          <Select
            value={issue.priority}
            onValueChange={(v) => {
              if (!v) return;
              updateIssue.mutate({
                id: issue.id,
                patch: { priority: v as IssuePriority },
              });
            }}
          >
            <SelectTrigger size="sm" className="h-6 w-auto min-w-[80px] text-micro">
              <SelectValue>{PRIORITY_META[issue.priority]?.label ?? "None"}</SelectValue>
            </SelectTrigger>
            <SelectContent>
              {(["none", "low", "medium", "high", "urgent"] as const).map((p) => (
                <SelectItem key={p} value={p}>
                  {PRIORITY_META[p].label}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>

          <span className="flex-1" />
          {!editing && (
            <button
              type="button"
              onClick={startEdit}
              className="inline-flex h-6 cursor-pointer items-center gap-1 rounded-md px-1.5 text-micro text-muted-foreground-2 hover:bg-secondary hover:text-foreground"
            >
              <Pencil className="size-3" />
              <span>Edit</span>
            </button>
          )}
        </div>

        {editing ? (
          <div className="flex flex-col gap-2">
            <Input
              autoFocus
              value={titleDraft}
              onChange={(e) => setTitleDraft(e.target.value)}
              className="h-8 text-label font-medium"
            />
            <Textarea
              value={descDraft}
              onChange={(e) => setDescDraft(e.target.value)}
              rows={5}
              placeholder="Add description…"
              onKeyDown={(e) => {
                if (e.key === "Enter" && (e.metaKey || e.ctrlKey)) {
                  e.preventDefault();
                  saveEdit();
                }
                if (e.key === "Escape") {
                  e.preventDefault();
                  setEditing(false);
                }
              }}
              className="min-h-[100px] font-mono text-micro leading-[17px]"
            />
            <div className="flex items-center justify-end gap-1.5">
              <Button
                type="button"
                variant="ghost"
                size="xs"
                onClick={() => setEditing(false)}
              >
                Cancel
              </Button>
              <Button
                type="button"
                size="xs"
                disabled={!titleDraft.trim() || updateIssue.isPending}
                onClick={saveEdit}
              >
                {updateIssue.isPending ? "Saving…" : "Save"}
              </Button>
            </div>
          </div>
        ) : (
          <>
            <h3 className="text-label leading-snug font-medium text-foreground">
              {issue.title}
            </h3>
            {issue.description?.trim() ? (
              <div className="text-caption leading-[1.55] text-foreground/90">
                <Markdown onUrlClick={(url) => void platform.openExternal(url)}>
                  {issue.description}
                </Markdown>
              </div>
            ) : (
              <button
                type="button"
                onClick={startEdit}
                className="w-fit cursor-pointer text-micro text-muted-foreground-3 hover:text-muted-foreground-1"
              >
                + Add description
              </button>
            )}
          </>
        )}
      </div>

      {/* Sub-issues */}
      <section className="flex flex-col gap-1.5">
        <div className="flex items-center justify-between gap-2">
          <span className="flex items-center gap-1.5 text-micro font-medium text-muted-foreground-1">
            <span>Sub-issues</span>
            {detail.subIssues.length > 0 && (
              <span className="rounded-sm bg-secondary px-1.5 py-0.5 text-[10.5px] leading-none text-muted-foreground-2 tabular-nums">
                {subDone}/{detail.subIssues.length}
              </span>
            )}
          </span>
          <button
            type="button"
            onClick={() => setAddingSub((v) => !v)}
            className="inline-flex h-6 cursor-pointer items-center gap-1 rounded-md px-1.5 text-micro text-muted-foreground-2 hover:bg-secondary hover:text-foreground"
          >
            <Plus className="size-3" />
            <span>Add</span>
          </button>
        </div>

        {addingSub && (
          <InlineIssueComposer
            projectId={issue.projectId ?? thread?.projectId}
            captainId={issue.captainId ?? (isBot ? botId : thread?.captainId)}
            parentIssue={issue}
            onCancel={() => setAddingSub(false)}
          />
        )}

        {detail.subIssues.length > 0 && (
          <div className="flex flex-col divide-y-[0.5px] divide-border-1 overflow-hidden rounded-lg border-[0.5px] border-border-1 bg-card/55">
            {detail.subIssues.map((sub) => (
              <div
                key={sub.id}
                className="flex items-center gap-1.5 px-2 py-1.5 transition-colors hover:bg-secondary/60"
              >
                <StatusSwitcher
                  status={sub.status}
                  onSelect={(next) =>
                    updateIssue.mutate({ id: sub.id, patch: { status: next } })
                  }
                />
                <button
                  type="button"
                  onClick={() => onFocusIssue(sub.id)}
                  className="flex min-w-0 flex-1 cursor-pointer items-center gap-1.5 text-left outline-none"
                >
                  <span className="shrink-0 font-mono text-[10.5px] text-muted-foreground-2 tabular-nums">
                    {sub.code}
                  </span>
                  <span
                    className={cn(
                      "min-w-0 flex-1 truncate text-caption",
                      sub.status === "done"
                        ? "text-muted-foreground-2 line-through"
                        : "text-foreground/90",
                    )}
                  >
                    {sub.title}
                  </span>
                </button>
                <PriorityBadge priority={sub.priority} />
              </div>
            ))}
          </div>
        )}
      </section>

      {/* Links (Threads & PRs) */}
      {(threadLinks.length > 0 || prLinks.length > 0) && (
        <section className="flex flex-col gap-1.5">
          <span className="text-micro font-medium text-muted-foreground-1">Links</span>
          <div className="flex flex-col gap-1">
            {threadLinks.map((link) => (
              <div
                key={link.id}
                className="group/lnk flex items-center gap-1.5 rounded-md border-[0.5px] border-border-1 bg-card/55 px-2 py-1.5"
              >
                <AppLink
                  to={`/threads/${link.threadId}`}
                  onClick={(e) => {
                    if (onNavigateThread && link.threadId) {
                      e.preventDefault();
                      onNavigateThread(link.threadId);
                    }
                  }}
                  className="flex min-w-0 flex-1 items-center gap-1.5 text-caption text-foreground/90 hover:text-foreground"
                >
                  {link.threadCode && (
                    <span className="shrink-0 rounded-sm bg-secondary px-1 font-mono text-[10.5px] text-muted-foreground-1 tabular-nums">
                      {link.threadCode}
                    </span>
                  )}
                  <span className="min-w-0 flex-1 truncate">
                    {link.threadTitle || link.threadId}
                  </span>
                </AppLink>
                <button
                  type="button"
                  aria-label="Remove link"
                  onClick={() =>
                    removeLink.mutate({ issueId: issue.id, linkId: link.id })
                  }
                  className="inline-flex size-5 shrink-0 cursor-pointer items-center justify-center rounded-sm text-muted-foreground-3 opacity-0 transition-opacity group-hover/lnk:opacity-100 hover:bg-secondary hover:text-foreground"
                >
                  <X className="size-3" />
                </button>
              </div>
            ))}
            {prLinks.map((link) => (
              <div
                key={link.id}
                className="group/lnk flex items-center gap-1.5 rounded-md border-[0.5px] border-border-1 bg-card/55 px-2 py-1.5"
              >
                <button
                  type="button"
                  onClick={() => link.prUrl && void platform.openExternal(link.prUrl)}
                  className="flex min-w-0 flex-1 cursor-pointer items-center gap-1.5 text-left font-mono text-micro text-foreground/90 hover:underline"
                >
                  <GitPullRequest className="size-3 shrink-0 text-success" />
                  <span className="truncate">
                    {link.repo ? `${link.repo}#${link.prNumber}` : `#${link.prNumber}`}
                  </span>
                </button>
                <button
                  type="button"
                  aria-label="Remove link"
                  onClick={() =>
                    removeLink.mutate({ issueId: issue.id, linkId: link.id })
                  }
                  className="inline-flex size-5 shrink-0 cursor-pointer items-center justify-center rounded-sm text-muted-foreground-3 opacity-0 transition-opacity group-hover/lnk:opacity-100 hover:bg-secondary hover:text-foreground"
                >
                  <X className="size-3" />
                </button>
              </div>
            ))}
          </div>
        </section>
      )}

      {/* Comments */}
      <section className="flex flex-col gap-2 border-t-[0.5px] border-border-1 pt-3">
        <span className="flex items-center gap-1.5 text-micro font-medium text-muted-foreground-1">
          <MessageSquare className="size-3 text-muted-foreground-2" />
          <span>Comments</span>
          <span className="rounded-sm bg-secondary px-1.5 py-0.5 text-[10.5px] leading-none text-muted-foreground-2 tabular-nums">
            {detail.comments.length}
          </span>
        </span>

        {detail.comments.length > 0 && (
          <div className="flex flex-col gap-1.5">
            {detail.comments.map((comment) => (
              <div
                key={comment.id}
                className="flex flex-col gap-1 rounded-lg border-[0.5px] border-border-1 bg-card/55 px-2.5 py-2"
              >
                <div className="flex items-center justify-between gap-2 text-[11px] text-muted-foreground-2">
                  <span className="font-medium text-foreground/85">
                    {comment.authorName ||
                      (comment.authorKind === "bot"
                        ? "Bot"
                        : comment.authorKind === "thread"
                          ? "Crew"
                          : "You")}
                  </span>
                  <span className="tabular-nums text-muted-foreground-3">
                    {formatRelativeTime(comment.createdAt)}
                  </span>
                </div>
                <div className="text-caption leading-[1.5] text-foreground/90">
                  <Markdown onUrlClick={(url) => void platform.openExternal(url)}>
                    {comment.body}
                  </Markdown>
                </div>
              </div>
            ))}
          </div>
        )}

        <form onSubmit={submitComment} className="flex flex-col gap-1.5">
          <textarea
            value={commentDraft}
            onChange={(e) => setCommentDraft(e.target.value)}
            rows={2}
            placeholder="Write a comment… (⌘Enter to post)"
            onKeyDown={(e) => {
              if (e.key === "Enter" && (e.metaKey || e.ctrlKey)) {
                e.preventDefault();
                submitComment();
              }
            }}
            className="w-full resize-none rounded-md border-[0.5px] border-border-1 bg-card/60 px-2.5 py-1.5 text-caption text-foreground outline-none placeholder:text-muted-foreground-3 focus-visible:border-border-3"
          />
          <div className="flex items-center justify-between gap-2">
            {confirmDelete ? (
              <div className="flex items-center gap-1">
                <Button
                  type="button"
                  variant="destructive"
                  size="xs"
                  disabled={deleteIssue.isPending}
                  onClick={handleDelete}
                >
                  {deleteIssue.isPending ? "Deleting…" : "Confirm delete"}
                </Button>
                <Button
                  type="button"
                  variant="ghost"
                  size="xs"
                  onClick={() => setConfirmDelete(false)}
                >
                  Cancel
                </Button>
              </div>
            ) : (
              <button
                type="button"
                onClick={() => setConfirmDelete(true)}
                className="inline-flex h-6 cursor-pointer items-center gap-1 rounded-md px-1.5 text-micro text-muted-foreground-3 transition-colors hover:bg-destructive-soft/50 hover:text-destructive"
              >
                <Trash2 className="size-3" />
                <span>Delete</span>
              </button>
            )}
            <Button
              type="submit"
              size="xs"
              disabled={!commentDraft.trim() || addComment.isPending}
            >
              <Send className="size-3" />
              <span>{addComment.isPending ? "Posting…" : "Comment"}</span>
            </Button>
          </div>
        </form>
      </section>
    </div>
  );
}

/* -------------------------------------------------------------------------- */
/* Issues Tab                                                                 */
/* -------------------------------------------------------------------------- */

export function IssuesTab({
  threadId,
  thread,
  isBot,
  focusedIssueId,
  onFocusIssue,
  onNavigateThread,
  className,
}: IssuesTabProps): React.JSX.Element {
  const nav = useNavigation();
  const platform = usePlatform();

  const [filter, setFilter] = React.useState<StatusFilter>("active");
  const [search, setSearch] = React.useState("");
  const [composerOpen, setComposerOpen] = React.useState(false);
  const [subIssueParent, setSubIssueParent] = React.useState<Issue | null>(null);
  const [expandedParents, setExpandedParents] = React.useState<Set<string>>(
    () => new Set(),
  );
  const [closedGroups, setClosedGroups] = React.useState<Set<IssueStatus>>(
    () => new Set(),
  );
  const [spawningIssueId, setSpawningIssueId] = React.useState<string | null>(null);

  const listParams = React.useMemo(() => {
    if (thread?.projectId) return { projectId: thread.projectId, limit: 250 };
    if (isBot) return { captainId: threadId, limit: 250 };
    return { threadId, limit: 250 };
  }, [thread?.projectId, isBot, threadId]);

  const issuesQuery = useIssues(listParams);
  const updateIssue = useUpdateIssue();
  const createThread = useCreateThread();

  const allIssues = issuesQuery.data ?? [];

  const handleSpawnCrew = React.useCallback(
    (issue: Issue) => {
      setSpawningIssueId(issue.id);
      const cfg = thread?.botConfig;
      const initialMessage = [
        `Work on issue ${issue.code}: ${issue.title}`,
        issue.description?.trim() ? `\n${issue.description.trim()}` : "",
      ]
        .filter(Boolean)
        .join("\n");

      createThread.mutate(
        {
          captainId: isBot ? threadId : thread?.captainId,
          projectId: issue.projectId ?? thread?.projectId,
          // Crew on cloud: every crew thread gets its own sandbox.
          runOn: crewRunsOnCloud(cfg) ? "cloud" : undefined,
          targetId: crewRunsOnCloud(cfg) ? undefined : (cfg?.crewTargetId ?? thread?.targetId),
          cwd: issue.projectId || thread?.projectId ? undefined : thread?.cwd,
          issueId: issue.id,
          createWorktree: true,
          title: issue.title,
          harness: cfg?.crewHarness ?? thread?.harness,
          modelKey: cfg?.crewModelKey ?? thread?.modelKey,
          routeId: cfg?.crewRouteId ?? thread?.routeId,
          effort: (cfg?.crewEffort as EffortLevel | undefined) ?? thread?.effort,
          initialMessage,
        },
        {
          onSuccess: (created) => {
            setSpawningIssueId(null);
            toast.success(`Spawned crew for ${issue.code}`, {
              description: created.title,
            });
            if (onNavigateThread) {
              onNavigateThread(created.id);
            } else {
              nav.push(`/threads/${created.id}`);
            }
          },
          onError: (err) => {
            setSpawningIssueId(null);
            toast.error(err.message || "Couldn't spawn crew thread");
          },
        },
      );
    },
    [createThread, isBot, nav, onNavigateThread, thread, threadId],
  );

  // Build parent -> children map and filter issues cleanly.
  const { groupedRoots, childrenByParent } = React.useMemo(() => {
    const q = search.trim().toLowerCase();
    const matchesSearch = (iss: Issue): boolean => {
      if (!q) return true;
      return (
        iss.code.toLowerCase().includes(q) ||
        iss.title.toLowerCase().includes(q) ||
        (iss.description ?? "").toLowerCase().includes(q) ||
        (iss.labels ?? []).some((l) => l.toLowerCase().includes(q))
      );
    };
    const matchesStatus = (st: IssueStatus): boolean => {
      if (filter === "all") return true;
      if (filter === "active") {
        return st === "todo" || st === "in_progress" || st === "in_review";
      }
      return st === filter;
    };

    const byId = new Map<string, Issue>();
    for (const iss of allIssues) byId.set(iss.id, iss);

    const childrenMap = new Map<string, Issue[]>();
    const roots: Issue[] = [];
    for (const iss of allIssues) {
      if (iss.parentIssueId && byId.has(iss.parentIssueId)) {
        const list = childrenMap.get(iss.parentIssueId) ?? [];
        list.push(iss);
        childrenMap.set(iss.parentIssueId, list);
      } else {
        roots.push(iss);
      }
    }

    const groups = new Map<IssueStatus, Issue[]>();
    for (const st of STATUS_ORDER) groups.set(st, []);

    for (const root of roots) {
      const kids = childrenMap.get(root.id) ?? [];
      const selfMatches = matchesStatus(root.status) && matchesSearch(root);
      const childMatches = kids.some(
        (k) => matchesStatus(k.status) && matchesSearch(k),
      );
      if (!selfMatches && !childMatches) continue;
      groups.get(root.status)?.push(root);
    }

    return { groupedRoots: groups, childrenByParent: childrenMap };
  }, [allIssues, filter, search]);

  if (focusedIssueId) {
    return (
      <IssueDetailView
        issueIdOrCode={focusedIssueId}
        thread={thread}
        isBot={isBot}
        botId={threadId}
        onBack={() => onFocusIssue(null)}
        onFocusIssue={(id) => onFocusIssue(id)}
        onSpawnCrew={handleSpawnCrew}
        spawningIssueId={spawningIssueId}
        onNavigateThread={onNavigateThread}
      />
    );
  }

  const toggleExpandParent = (id: string) => {
    setExpandedParents((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  };

  const toggleGroup = (st: IssueStatus) => {
    setClosedGroups((prev) => {
      const next = new Set(prev);
      if (next.has(st)) next.delete(st);
      else next.add(st);
      return next;
    });
  };

  const visibleStatuses = STATUS_ORDER.filter(
    (st) => (groupedRoots.get(st)?.length ?? 0) > 0,
  );

  const renderIssueRow = (issue: Issue, depth = 0): React.JSX.Element => {
    const kids = childrenByParent.get(issue.id) ?? [];
    const totalSubs = Math.max(kids.length, issue.subIssueCount ?? 0);
    const doneSubs =
      kids.length > 0
        ? kids.filter((k) => k.status === "done").length
        : (issue.subIssueDoneCount ?? 0);
    const isExpanded = expandedParents.has(issue.id);
    const threadLinks = (issue.links ?? []).filter((l) => l.kind === "thread");
    const prLinks = (issue.links ?? []).filter((l) => l.kind === "pr");

    return (
      <div key={issue.id} className="flex flex-col">
        <div
          data-slot="issue-row"
          style={depth > 0 ? { paddingLeft: 12 + depth * 12 } : undefined}
          className="group/iss flex items-start gap-1.5 rounded-md px-1.5 py-1.5 transition-colors hover:bg-secondary/75"
        >
          {totalSubs > 0 ? (
            <button
              type="button"
              aria-label={isExpanded ? "Collapse sub-issues" : "Expand sub-issues"}
              onClick={() => toggleExpandParent(issue.id)}
              className="mt-0.5 inline-flex size-4 shrink-0 cursor-pointer items-center justify-center rounded-sm text-muted-foreground-3 hover:bg-secondary hover:text-foreground"
            >
              <ChevronRight
                className={cn(
                  "size-3 transition-transform duration-150",
                  isExpanded && "rotate-90",
                )}
              />
            </button>
          ) : (
            <span className="mt-0.5 w-4 shrink-0" />
          )}

          <StatusSwitcher
            status={issue.status}
            onSelect={(next) =>
              updateIssue.mutate(
                { id: issue.id, patch: { status: next } },
                {
                  onError: (err) => toast.error(err.message || "Update failed"),
                },
              )
            }
          />

          <div className="flex min-w-0 flex-1 flex-col gap-0.5">
            <div className="flex min-w-0 items-center gap-1.5">
              <button
                type="button"
                onClick={() => onFocusIssue(issue.id)}
                className="flex min-w-0 flex-1 cursor-pointer items-center gap-1.5 text-left outline-none"
              >
                <span className="shrink-0 font-mono text-[10.5px] text-muted-foreground-2 tabular-nums">
                  {issue.code}
                </span>
                <span
                  className={cn(
                    "min-w-0 flex-1 truncate text-caption font-medium",
                    issue.status === "done" || issue.status === "cancelled"
                      ? "text-muted-foreground-2 line-through"
                      : "text-foreground/90 group-hover/iss:text-foreground",
                  )}
                >
                  {issue.title}
                </span>
              </button>

              <div className="flex shrink-0 items-center gap-0.5 opacity-0 transition-opacity group-hover/iss:opacity-100 focus-within:opacity-100 pointer-coarse:opacity-100">
                <Tooltip>
                  <TooltipTrigger
                    render={
                      <button
                        type="button"
                        aria-label={`Add sub-issue to ${issue.code}`}
                        onClick={(e) => {
                          e.stopPropagation();
                          setSubIssueParent(issue);
                          setComposerOpen(false);
                        }}
                        className="inline-flex size-5 cursor-pointer items-center justify-center rounded-sm text-muted-foreground-2 hover:bg-card-hover hover:text-foreground"
                      />
                    }
                  >
                    <Plus className="size-3" />
                  </TooltipTrigger>
                  <TooltipContent side="top">Add sub-issue</TooltipContent>
                </Tooltip>

                <Tooltip>
                  <TooltipTrigger
                    render={
                      <button
                        type="button"
                        aria-label={`Spawn crew for ${issue.code}`}
                        disabled={spawningIssueId === issue.id}
                        onClick={(e) => {
                          e.stopPropagation();
                          handleSpawnCrew(issue);
                        }}
                        className="inline-flex h-5 cursor-pointer items-center gap-0.5 rounded-sm border-[0.5px] border-border-2 bg-button px-1.5 text-[10.5px] font-medium text-foreground shadow-plate hover:bg-button-hover disabled:opacity-50"
                      />
                    }
                  >
                    <Play className="size-2.5 fill-current" />
                    <span>Crew</span>
                  </TooltipTrigger>
                  <TooltipContent side="top">Spawn crew thread</TooltipContent>
                </Tooltip>
              </div>
            </div>

            {(issue.priority !== "none" ||
              totalSubs > 0 ||
              threadLinks.length > 0 ||
              prLinks.length > 0) && (
              <div className="flex flex-wrap items-center gap-1.5 text-[10.5px] text-muted-foreground-2">
                <PriorityBadge priority={issue.priority} />
                {totalSubs > 0 && (
                  <span className="rounded-sm bg-secondary/80 px-1 py-px font-mono tabular-nums text-muted-foreground-2">
                    {doneSubs}/{totalSubs}
                  </span>
                )}
                {threadLinks.slice(0, 2).map((lnk) => (
                  <AppLink
                    key={lnk.id}
                    to={`/threads/${lnk.threadId}`}
                    onClick={(e) => {
                      e.stopPropagation();
                      if (onNavigateThread && lnk.threadId) {
                        e.preventDefault();
                        onNavigateThread(lnk.threadId);
                      }
                    }}
                    className="rounded-sm border-[0.5px] border-border-1 bg-card px-1 py-px font-mono text-muted-foreground-1 hover:border-border-2 hover:text-foreground tabular-nums"
                  >
                    {lnk.threadCode || "Thread"}
                  </AppLink>
                ))}
                {prLinks.slice(0, 2).map((lnk) => (
                  <button
                    key={lnk.id}
                    type="button"
                    onClick={(e) => {
                      e.stopPropagation();
                      if (lnk.prUrl) void platform.openExternal(lnk.prUrl);
                    }}
                    className="inline-flex cursor-pointer items-center gap-0.5 rounded-sm border-[0.5px] border-border-1 bg-card px-1 py-px font-mono text-muted-foreground-1 hover:border-border-2 hover:text-foreground tabular-nums"
                  >
                    <GitPullRequest className="size-2.5 text-success" />
                    <span>
                      {lnk.repo ? `${lnk.repo}#${lnk.prNumber}` : `#${lnk.prNumber}`}
                    </span>
                  </button>
                ))}
              </div>
            )}
          </div>
        </div>

        {isExpanded && kids.length > 0 && (
          <div className="flex flex-col border-l-[0.5px] border-border-1 ml-3.5">
            {kids.map((child) => renderIssueRow(child, depth + 1))}
          </div>
        )}
      </div>
    );
  };

  return (
    <div
      data-slot="workspace-issues-tab"
      className={cn("flex flex-col gap-2.5 px-3 py-3", className)}
    >
      {/* Search + Actions */}
      <div className="flex items-center gap-1.5">
        <div className="relative flex min-w-0 flex-1 items-center">
          <Search className="pointer-events-none absolute left-2 size-3.5 text-muted-foreground-3" />
          <input
            value={search}
            onChange={(e) => setSearch(e.target.value)}
            placeholder="Filter issues…"
            aria-label="Filter issues"
            className="h-7 w-full rounded-md border-[0.5px] border-border-1 bg-card/60 pr-6 pl-7 text-caption text-foreground outline-none placeholder:text-muted-foreground-3 focus-visible:border-border-3"
          />
          {search && (
            <button
              type="button"
              aria-label="Clear search"
              onClick={() => setSearch("")}
              className="absolute right-1.5 inline-flex size-4 cursor-pointer items-center justify-center rounded-sm text-muted-foreground-3 hover:text-foreground"
            >
              <X className="size-3" />
            </button>
          )}
        </div>

        <button
          type="button"
          onClick={() => {
            setSubIssueParent(null);
            setComposerOpen((v) => !v);
          }}
          className="inline-flex h-7 shrink-0 cursor-pointer items-center gap-1 rounded-md border-[0.5px] border-border-2 bg-button px-2 text-micro font-medium text-foreground shadow-plate transition-colors hover:bg-button-hover"
        >
          <Plus className="size-3" />
          <span>New</span>
        </button>

        {thread?.projectId && (
          <GitHubImportPopover
            projectId={thread.projectId}
            captainId={isBot ? threadId : thread.captainId}
          />
        )}
      </div>

      {/* Status filter pills */}
      <div className="no-scrollbar flex items-center gap-1 overflow-x-auto pb-0.5">
        {STATUS_FILTER_PILLS.map((pill) => {
          const active = filter === pill.id;
          return (
            <button
              key={pill.id}
              type="button"
              aria-pressed={active}
              onClick={() => setFilter(pill.id)}
              className={cn(
                "h-6 shrink-0 cursor-pointer rounded-md px-2 text-micro font-medium transition-colors",
                active
                  ? "bg-secondary text-foreground shadow-[inset_0_0_0_0.5px_var(--border-2)]"
                  : "text-muted-foreground-2 hover:bg-secondary/50 hover:text-foreground",
              )}
            >
              {pill.label}
            </button>
          );
        })}
      </div>

      {/* Inline composer (new issue or sub-issue) */}
      {(composerOpen || subIssueParent) && (
        <InlineIssueComposer
          projectId={thread?.projectId}
          captainId={isBot ? threadId : thread?.captainId}
          parentIssue={subIssueParent}
          onCreated={(created) => {
            if (created.parentIssueId) {
              setExpandedParents((prev) => new Set(prev).add(created.parentIssueId!));
            }
          }}
          onCancel={() => {
            setComposerOpen(false);
            setSubIssueParent(null);
          }}
        />
      )}

      {/* Issue list */}
      {issuesQuery.isLoading ? (
        <div className="flex flex-col gap-2" aria-hidden="true">
          {Array.from({ length: 5 }, (_, i) => (
            <div
              key={i}
              className="flex items-center gap-2 rounded-md border-[0.5px] border-border-1 bg-card/45 px-2.5 py-2"
            >
              <Skeleton className="size-3.5 rounded-full" />
              <Skeleton className="h-3 w-12 rounded-[3px]" />
              <Skeleton className="h-3 flex-1 rounded-[3px]" />
            </div>
          ))}
        </div>
      ) : visibleStatuses.length === 0 ? (
        <div className="rounded-lg border-[0.5px] border-dashed border-border-2 px-3 py-5 text-center">
          <p className="text-caption text-foreground/85">
            {search.trim() ? "No matching issues" : "No issues here yet"}
          </p>
          <p className="mt-0.5 text-micro text-muted-foreground-2">
            {search.trim()
              ? "Try a different filter or search term."
              : "Create an issue to track work and spawn crew threads directly from it."}
          </p>
        </div>
      ) : (
        <div className="flex flex-col gap-2.5">
          {visibleStatuses.map((st) => {
            const items = groupedRoots.get(st) ?? [];
            const meta = STATUS_META[st];
            const StIcon = meta.Icon;
            const open = !closedGroups.has(st);
            return (
              <Collapsible
                key={st}
                open={open}
                onOpenChange={() => toggleGroup(st)}
                className="flex flex-col gap-1"
              >
                <CollapsibleTrigger
                  render={
                    <button
                      type="button"
                      className="flex w-full cursor-pointer items-center gap-1.5 rounded-md px-1 py-0.5 text-left text-micro font-medium text-muted-foreground-1 outline-none hover:text-foreground"
                    />
                  }
                >
                  <ChevronRight
                    className={cn(
                      "size-3 shrink-0 text-muted-foreground-3 transition-transform duration-150",
                      open && "rotate-90",
                    )}
                  />
                  <StIcon className={cn("size-3 shrink-0", meta.iconClass)} />
                  <span>{meta.label}</span>
                  <span className="rounded-sm bg-secondary px-1.5 py-0.5 text-[10.5px] leading-none text-muted-foreground-2 tabular-nums">
                    {items.length}
                  </span>
                </CollapsibleTrigger>
                <CollapsibleContent>
                  <div className="flex flex-col gap-0.5">
                    {items.map((iss) => renderIssueRow(iss, 0))}
                  </div>
                </CollapsibleContent>
              </Collapsible>
            );
          })}
        </div>
      )}
    </div>
  );
}
