import * as React from "react";
import { Check, ChevronDown, ChevronRight, Folder, Inbox, X } from "lucide-react";
import {
  useCreateIssue, useProjects, type Issue, type IssuePriority, type IssueStatus,
} from "@ton618/core";
import {
  Button, Dialog, DialogContent, DialogTitle, DropdownMenu, DropdownMenuContent,
  DropdownMenuItem, DropdownMenuTrigger, Input, Kbd, Pressable, Textarea, buttonVariants, cn, toast,
} from "@ton618/ui";
import { ISSUE_PRIORITY_LABEL, ISSUE_STATUS_LABEL } from "../workspace-panel/issue-model";
import { IssueStatusIcon, PriorityBars, PriorityPicker, StatusPicker } from "../workspace-panel/issue-primitives";

const FIELD =
  "rounded-none border-0 bg-transparent p-0 shadow-none placeholder:text-muted-foreground-3 focus-visible:shadow-none";
const PROPERTY = cn(
  buttonVariants({ variant: "ghost", size: "sm" }),
  "h-7 gap-1 border-0 bg-transparent px-1 text-[12.5px] hover:bg-secondary/70 sm:gap-1.5 sm:px-1.5 md:px-1.5",
);
const CHEVRON = "size-3 text-muted-foreground-3";
const SHORTCUT = "h-4 min-w-4 rounded-sm border-0 px-1 text-[11px]";

function ProjectPicker({ value, onChange }: {
  value?: string;
  onChange: (id?: string) => void;
}) {
  const { data: projects } = useProjects();
  const current = projects?.find((project) => project.id === value);
  if (!projects?.length) return null;
  return (
    <DropdownMenu>
      <DropdownMenuTrigger
        render={
          <Pressable
            type="button" className={cn(PROPERTY, "min-w-10 max-w-40 shrink")}
            aria-label={`Project: ${current?.name ?? "None"}`}
          />
        }
      >
        <Folder className="size-3.5 shrink-0" />
        <span className="truncate max-[380px]:hidden">{current?.name ?? "Project"}</span>
        <ChevronDown className={CHEVRON} />
      </DropdownMenuTrigger>
      <DropdownMenuContent align="start" className="flat-overlay max-h-60 w-52 overflow-y-auto">
        <DropdownMenuItem className="text-caption" onClick={() => onChange()}>
          No project
          {!value && <Check className="ml-auto size-3" />}
        </DropdownMenuItem>
        {projects.map((project) => (
          <DropdownMenuItem key={project.id} className="text-caption" onClick={() => onChange(project.id)}>
            <span className="truncate">{project.name}</span>
            {project.id === value && <Check className="ml-auto size-3" />}
          </DropdownMenuItem>
        ))}
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

export function NewIssueDialog({ onClose, onCreated }: {
  onClose: () => void;
  onCreated: (issue: Issue) => void;
}): React.JSX.Element {
  const titleField = React.useRef<HTMLInputElement>(null);
  const [title, setTitle] = React.useState("");
  const [description, setDescription] = React.useState("");
  const [status, setStatus] = React.useState<IssueStatus>("todo");
  const [priority, setPriority] = React.useState<IssuePriority>("normal");
  const [projectId, setProjectId] = React.useState<string>();
  const create = useCreateIssue();
  const canSubmit = Boolean(title.trim()) && !create.isPending;

  function submit(event: React.FormEvent) {
    event.preventDefault();
    if (!canSubmit) return;
    create.mutate(
      { title: title.trim(), description: description.trim() || undefined, status, priority, projectId },
      {
        onSuccess: (issue) => {
          toast.success(`Created ${issue.code}`);
          onCreated(issue);
          onClose();
        },
        onError: (error) => toast.error(error.message || "Couldn't create issue"),
      },
    );
  }

  return (
    <Dialog open onOpenChange={(open) => { if (!open && !create.isPending) onClose(); }}>
      <DialogContent
        initialFocus={titleField}
        showCloseButton={false}
        className="w-[calc(100%-2rem)] gap-0 p-0 sm:max-w-[45rem]"
      >
        <form
          data-slot="new-issue-dialog"
          onSubmit={submit}
          onKeyDown={(event) => {
            if (event.key !== "Enter" || event.nativeEvent.isComposing || !(event.ctrlKey || event.metaKey)) return;
            event.preventDefault();
            event.currentTarget.requestSubmit();
          }}
        >
          <div className="flex h-11 items-center gap-2 border-b-[0.5px] border-border-1 pr-2 pl-4 text-label font-medium text-muted-foreground-1">
            <span className="inline-flex items-center gap-1.5"><Inbox className="size-3.5" /> Workspace</span>
            <ChevronRight className="size-3 text-muted-foreground-3" />
            <DialogTitle className="text-label font-medium text-foreground">New issue</DialogTitle>
            <Button
              type="button" variant="ghost" size="icon-sm" className="ml-auto size-7"
              aria-label="Close" aria-keyshortcuts="Escape" disabled={create.isPending} onClick={onClose}
            >
              <X />
            </Button>
          </div>
          <div className="flex flex-col gap-1.5 px-4 pt-3.5 pb-2">
            <Input
              ref={titleField} value={title} aria-label="Issue title" placeholder="Issue title…"
              onChange={(event) => setTitle(event.target.value)}
              className={cn(FIELD, "h-6 text-[15px] leading-6 font-medium")}
            />
            <Textarea
              value={description} aria-label="Description" placeholder="Add description… (markdown supported)"
              onChange={(event) => setDescription(event.target.value)}
              className={cn(FIELD, "max-h-[40dvh] min-h-20 resize-none overflow-y-auto text-[13px] leading-5")}
            />
          </div>
          <div className="flex items-center justify-between gap-2 px-2 pb-2 sm:pl-2.5">
            <div className="flex min-w-0 items-center gap-0.5 sm:gap-1">
              <StatusPicker
                value={status} onSelect={setStatus} triggerClassName={cn(PROPERTY, "min-w-10 shrink")}
                ariaLabel={`Status: ${ISSUE_STATUS_LABEL[status]}`}
              >
                <IssueStatusIcon status={status} size={13} />
                <span className="truncate">{ISSUE_STATUS_LABEL[status]}</span>
                <ChevronDown className={CHEVRON} />
              </StatusPicker>
              <PriorityPicker
                value={priority} onSelect={setPriority} triggerClassName={PROPERTY}
                ariaLabel={`Priority: ${ISSUE_PRIORITY_LABEL[priority]}`}
              >
                <PriorityBars priority={priority} />
                <span className="max-[380px]:hidden">{ISSUE_PRIORITY_LABEL[priority]}</span>
                <ChevronDown className={CHEVRON} />
              </PriorityPicker>
              <ProjectPicker value={projectId} onChange={setProjectId} />
            </div>
            <Button
              type="submit" variant="primary" size="sm" className="h-7 px-3 text-[12.5px] md:px-3"
              disabled={!canSubmit} aria-label="Create issue" aria-keyshortcuts="Meta+Enter Control+Enter"
            >
              {create.isPending ? "Creating…" : "Create"}
            </Button>
          </div>
          <div className="flex h-10 items-center justify-end gap-4 border-t-[0.5px] border-border-1 px-4 text-caption text-muted-foreground-2">
            <span className="inline-flex items-center gap-1.5"><Kbd className={SHORTCUT}>⌘↵</Kbd> Create</span>
            <span className="inline-flex items-center gap-1.5"><Kbd className={SHORTCUT}>Esc</Kbd> Close</span>
          </div>
        </form>
      </DialogContent>
    </Dialog>
  );
}
