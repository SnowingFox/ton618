import * as React from "react";
import { Check, CircleDashed, Folder, X } from "lucide-react";
import {
  useCreateIssue, useProjects, type Issue, type IssuePriority, type IssueStatus,
} from "@ton618/core";
import {
  Button, Dialog, DialogContent, DialogTitle, DropdownMenu, DropdownMenuContent,
  DropdownMenuItem, DropdownMenuTrigger, Input, Pressable, Textarea, cn, toast,
} from "@ton618/ui";
import { ISSUE_PRIORITY_LABEL, ISSUE_STATUS_LABEL } from "../workspace-panel/issue-model";
import { IssueStatusIcon, PriorityBars, PriorityPicker, StatusPicker } from "../workspace-panel/issue-primitives";

const FIELD =
  "rounded-none border-0 bg-transparent p-0 shadow-none placeholder:text-muted-foreground-3 focus-visible:shadow-none";
const PROPERTY =
  "inline-flex h-7 min-w-0 cursor-pointer items-center gap-1.5 rounded border-[0.5px] border-border-2 bg-button px-2 text-caption font-medium text-muted-foreground-1 shadow-plate transition-colors duration-100 hover:bg-button-hover hover:text-foreground outline-none focus-visible:ring-2 focus-visible:ring-ring/25";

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
        render={<Pressable className={cn(PROPERTY, "max-w-32")} aria-label={`Project: ${current?.name ?? "None"}`} />}
      >
        <Folder className="size-3.5 shrink-0" />
        <span className="truncate">{current?.name ?? "Project"}</span>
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
        className="gap-0 p-0 sm:max-w-[35rem]"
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
          <div className="flex items-center justify-between pt-2 pr-2 pl-4">
            <DialogTitle className="flex items-center gap-1.5 text-caption font-medium text-muted-foreground-1">
              <CircleDashed className="size-3.5" /> New issue
            </DialogTitle>
            <Button
              type="button" variant="ghost" size="icon-sm" className="size-7"
              aria-label="Close" disabled={create.isPending} onClick={onClose}
            >
              <X />
            </Button>
          </div>
          <div className="flex flex-col gap-2 px-4 pt-2 pb-4">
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
          <div className="flex flex-wrap items-center gap-2 border-t-[0.5px] border-border-1 px-3 py-2.5">
            <div className="flex min-w-0 flex-wrap items-center gap-1.5">
              <StatusPicker
                value={status} onSelect={setStatus} triggerClassName={PROPERTY}
                ariaLabel={`Status: ${ISSUE_STATUS_LABEL[status]}`}
              >
                <IssueStatusIcon status={status} size={13} />
                {ISSUE_STATUS_LABEL[status]}
              </StatusPicker>
              <PriorityPicker
                value={priority} onSelect={setPriority} triggerClassName={PROPERTY}
                ariaLabel={`Priority: ${ISSUE_PRIORITY_LABEL[priority]}`}
              >
                <PriorityBars priority={priority} />
                {ISSUE_PRIORITY_LABEL[priority]}
              </PriorityPicker>
              <ProjectPicker value={projectId} onChange={setProjectId} />
            </div>
            <div className="ml-auto flex items-center gap-1.5">
              <Button type="button" variant="ghost" size="sm" className="h-7" disabled={create.isPending} onClick={onClose}>
                Cancel
              </Button>
              <Button
                type="submit" variant="primary" shape="pill" size="sm" className="h-7"
                disabled={!canSubmit} aria-keyshortcuts="Meta+Enter Control+Enter" title="Create issue (⌘/Ctrl + Enter)"
              >
                {create.isPending ? "Creating…" : "Create issue"}
              </Button>
            </div>
          </div>
        </form>
      </DialogContent>
    </Dialog>
  );
}
