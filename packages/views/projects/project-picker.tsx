import * as React from "react";
import { Check, ChevronDown, Folder, Plus, Search } from "lucide-react";
import type { ExecutionTarget, Project } from "@ton618/core";
import {
  AutoHeight,
  Input,
  Popover,
  PopoverContent,
  PopoverTrigger,
  Pressable,
  SelectItem,
  SelectSeparator,
  cn,
} from "@ton618/ui";
import { filterProjects } from "./new-project-model";
import {
  projectScope,
  projectSecondaryContext,
  projectUnavailableReason,
} from "./project-picker-model";
import {
  ProjectInfoTooltip,
  ProjectKindIcon,
  ProjectPickerRow,
  ProjectScopeBadge,
} from "./project-picker-row";

/**
 * Shared Project Picker popover (TON-139, TON-594) used across New/Edit Captain,
 * New Workstream, New Machine, and other forms. Keeps legacy Select helpers exported
 * so existing callers and tests stay intact.
 */

/** Value of the "Add project" row in a project Select. It is never stored as a selection. */
export const ADD_PROJECT_VALUE = "__add_project__";

/** Routes a project Select change: "Add project" opens the dialog, any other value is a pick. */
export function routeProjectPick(
  value: unknown,
  handlers: { onPick: (value: string) => void; onAdd: () => void },
): void {
  if (value === null || value === undefined || value === "") return;
  if (value === ADD_PROJECT_VALUE) {
    handlers.onAdd();
    return;
  }
  handlers.onPick(String(value));
}

/** Icon and label of every "Add project" row. */
export function AddProjectLabel(): React.JSX.Element {
  return (
    <>
      <Plus className="size-3.5 text-muted-foreground-1" aria-hidden="true" />
      <span className="font-medium text-foreground">Add project</span>
    </>
  );
}

/** Last rows of a project Select: a separator, then "Add project" (`ADD_PROJECT_VALUE`). */
export function ProjectPickerFooter(): React.JSX.Element {
  return (
    <>
      <SelectSeparator />
      <SelectItem value={ADD_PROJECT_VALUE} data-action="add-project">
        <AddProjectLabel />
      </SelectItem>
    </>
  );
}

/** Muted guidance for a workspace without projects: "No projects yet · Add project". */
export function NoProjectsHint({
  onAdd,
  lead = "No projects yet",
  className,
}: {
  onAdd: () => void;
  lead?: string;
  className?: string;
}): React.JSX.Element {
  return (
    <span
      data-slot="no-projects-hint"
      className={cn("text-micro text-muted-foreground-2", className)}
    >
      {lead}
      <span aria-hidden="true"> · </span>
      <Pressable
        type="button"
        onClick={onAdd}
        className="cursor-pointer rounded-sm font-medium text-muted-foreground-1 underline-offset-2 transition-colors duration-150 outline-none hover:text-foreground hover:underline focus-visible:text-foreground focus-visible:underline"
      >
        Add project
      </Pressable>
    </span>
  );
}

type PickerRow =
  | { kind: "none"; disabled: false }
  | { kind: "project"; project: Project; secondary?: string; unavailableReason?: string; disabled: boolean };

export interface ProjectPickerProps {
  projects: readonly Project[];
  /** Selected project id, or `noneValue` when no project is chosen. */
  value: string;
  noneValue?: string;
  noneLabel?: string;
  allowNone?: boolean;
  /** Optional override when the selected project is archived or not yet in `projects`. */
  selectedProject?: Project | null;
  /** Shown as a quiet info icon tooltip beside the trigger (e.g. edited captain whose project broke later). */
  selectedProblem?: string;
  /** Available targets for checking usability & showing machine context; undefined while loading. */
  targets?: readonly ExecutionTarget[];
  /** Whether Cloud sandboxes are available in this context. */
  cloudEnabled?: boolean;
  /** Available cloud machines in this context. */
  machines?: readonly { id: string }[];
  /** True when the picker chooses a project for a new shared cloud machine. */
  requireCloudMachine?: boolean;
  onSelect: (projectId: string, project?: Project) => void;
  onAddProject?: () => void;
  triggerRef?: React.Ref<HTMLButtonElement>;
  triggerClassName?: string;
  align?: "start" | "end";
  ariaLabel?: string;
  /** Show search input inside the popover (defaults to true when 6+ projects exist). */
  searchable?: boolean;
  /** Render the trigger inside a boxed form field instead of a borderless inline dialog trigger. */
  variant?: "inline" | "field";
}

export function ProjectPicker({
  projects,
  value,
  noneValue = "__none__",
  noneLabel = "No project",
  allowNone = true,
  selectedProject: selectedOverride,
  selectedProblem,
  targets,
  cloudEnabled = false,
  machines,
  requireCloudMachine = false,
  onSelect,
  onAddProject,
  triggerRef,
  triggerClassName,
  align = "end",
  ariaLabel = "Project",
  searchable,
  variant = "inline",
}: ProjectPickerProps): React.JSX.Element {
  const [open, setOpen] = React.useState(false);
  const [query, setQuery] = React.useState("");
  const [active, setActive] = React.useState(0);
  const [shownQuery, setShownQuery] = React.useState("");
  const listRef = React.useRef<HTMLDivElement>(null);

  const selected =
    value === noneValue
      ? null
      : (selectedOverride ?? projects.find((p) => p.id === value) ?? null);

  const targetsById = React.useMemo(() => {
    const map = new Map<string, ExecutionTarget>();
    for (const t of targets ?? []) map.set(t.id, t);
    return map;
  }, [targets]);

  const availability = React.useMemo(
    () => ({ targets, cloudEnabled, machines, requireCloudMachine }),
    [targets, cloudEnabled, machines, requireCloudMachine],
  );

  const showSearch = searchable ?? projects.length >= 6;
  const matches = React.useMemo(
    () => (query.trim() ? filterProjects(projects, query) : projects),
    [projects, query],
  );

  const rows = React.useMemo<PickerRow[]>(() => {
    const out: PickerRow[] = [];
    if (allowNone && !query.trim()) {
      out.push({ kind: "none", disabled: false });
    }
    for (const project of matches) {
      const unavailableReason = projectUnavailableReason(project, availability);
      out.push({
        kind: "project",
        project,
        secondary: projectSecondaryContext(project, targetsById),
        unavailableReason,
        disabled: Boolean(unavailableReason),
      });
    }
    return out;
  }, [allowNone, query, matches, availability, targetsById]);

  const firstEnabledIndex = React.useMemo(
    () => rows.findIndex((r) => !r.disabled),
    [rows],
  );

  // Reset highlight in the same render as query change so Enter never picks a stale row (TON-570).
  if (shownQuery !== query) {
    setShownQuery(query);
    setActive(firstEnabledIndex >= 0 ? firstEnabledIndex : 0);
  }

  const handleOpenChange = (nextOpen: boolean) => {
    setOpen(nextOpen);
    setQuery("");
    setShownQuery("");
    if (!nextOpen) return;
    // Compute initial highlight against the unfiltered list so reopening after search lands on the selected item.
    const offset = allowNone ? 1 : 0;
    const selectedIdx = selected
      ? projects.findIndex(
          (p) => p.id === selected.id && !projectUnavailableReason(p, availability),
        )
      : -1;
    if (selectedIdx >= 0) {
      setActive(offset + selectedIdx);
    } else if (allowNone) {
      setActive(0);
    } else {
      const first = projects.findIndex((p) => !projectUnavailableReason(p, availability));
      setActive(first >= 0 ? first : 0);
    }
  };

  const setListNode = React.useCallback(
    (node: HTMLDivElement | null) => {
      const mounted = !listRef.current && Boolean(node);
      listRef.current = node;
      if (mounted && node && !showSearch) node.focus();
    },
    [showSearch],
  );

  React.useEffect(() => {
    listRef.current
      ?.querySelector<HTMLElement>(`[data-index="${active}"]`)
      ?.scrollIntoView({ block: "nearest" });
  }, [active]);

  const move = (delta: 1 | -1) => {
    if (rows.length === 0) return;
    let next = active;
    for (let step = 0; step < rows.length; step++) {
      next = (next + delta + rows.length) % rows.length;
      if (!rows[next]?.disabled) {
        setActive(next);
        return;
      }
    }
  };

  const pickRow = (row: PickerRow | undefined) => {
    if (!row || row.disabled) return;
    handleOpenChange(false);
    if (row.kind === "none") onSelect(noneValue, undefined);
    else onSelect(row.project.id, row.project);
  };

  const handleKeyDown = (e: React.KeyboardEvent) => {
    // Let focused interactive buttons (e.g. Info tooltip button, Add project) handle Enter/Space natively.
    if (e.target instanceof HTMLElement && e.target.closest("button")) return;
    if (e.key === "ArrowDown") {
      e.preventDefault();
      move(1);
    } else if (e.key === "ArrowUp") {
      e.preventDefault();
      move(-1);
    } else if (e.key === "Enter" && !e.nativeEvent.isComposing) {
      e.preventDefault();
      pickRow(rows[active]);
    }
  };

  const triggerBase =
    variant === "field"
      ? "flex h-8 w-full min-w-0 cursor-pointer items-center justify-between gap-2 rounded-md border-[0.5px] border-border-2 bg-input/40 px-2.5 text-caption text-foreground transition-colors outline-none hover:bg-secondary/50 focus-visible:border-border-3"
      : "inline-flex h-8 min-w-0 cursor-pointer items-center justify-end gap-1.5 rounded-md border-0 bg-transparent px-2 text-caption font-medium text-foreground transition-colors duration-150 outline-none hover:bg-secondary/65 aria-expanded:bg-secondary/75 focus-visible:ring-0";

  const hasNoneRow = rows[0]?.kind === "none";
  const hasProjectRows = rows.some((r) => r.kind === "project");

  return (
    <div className={cn("flex min-w-0 items-center gap-1", variant === "field" ? "w-full" : "justify-end")}>
      {selectedProblem && (
        <ProjectInfoTooltip
          reason={selectedProblem}
          label="Project unavailable"
          side="top"
        />
      )}
      <Popover open={open} onOpenChange={handleOpenChange}>
        <PopoverTrigger
          render={
            <Pressable
              ref={triggerRef}
              type="button"
              role="combobox"
              aria-label={ariaLabel}
              aria-expanded={open}
              aria-haspopup="listbox"
              aria-invalid={selectedProblem ? true : undefined}
              data-slot="project-picker-trigger"
              className={cn(triggerBase, triggerClassName)}
            />
          }
        >
          <span className="flex min-w-0 items-center gap-1.5">
            <ProjectKindIcon
              project={selected}
              className="text-muted-foreground-2"
            />
            <span
              className={cn(
                "truncate",
                !selected && "font-normal text-muted-foreground-2",
              )}
            >
              {selected ? selected.name : noneLabel}
            </span>
            {selected && <ProjectScopeBadge scope={projectScope(selected)} />}
          </span>
          <ChevronDown
            aria-hidden="true"
            className="size-3.5 shrink-0 text-muted-foreground-2"
          />
        </PopoverTrigger>

        <PopoverContent
          data-slot="project-picker-popover"
          align={align}
          sideOffset={6}
          className="w-[304px] max-w-[calc(100vw-2rem)] gap-0 overflow-hidden p-0 flat-overlay"
          initialFocus={showSearch ? false : listRef}
        >
          {showSearch && (
            <div className="flex h-9 items-center gap-2 border-b-[0.5px] border-border-1 px-3">
              <Search
                aria-hidden="true"
                className="size-3.5 shrink-0 text-muted-foreground-2"
              />
              <Input
                autoFocus
                value={query}
                onChange={(e) => setQuery(e.target.value)}
                onKeyDown={handleKeyDown}
                placeholder="Search projects"
                aria-label="Search projects"
                autoComplete="off"
                spellCheck={false}
                className="h-full min-w-0 flex-1 rounded-none border-0 bg-transparent px-0 py-0 text-caption text-foreground shadow-none outline-none placeholder:text-muted-foreground-2 focus-visible:border-0 focus-visible:ring-0 focus-visible:shadow-none max-sm:text-[16px]"
              />
            </div>
          )}

          <AutoHeight>
            <div
              ref={setListNode}
              role="listbox"
              aria-label="Projects"
              tabIndex={showSearch ? undefined : -1}
              onKeyDown={showSearch ? undefined : handleKeyDown}
              className="no-scrollbar flex max-h-[min(320px,50dvh)] flex-col overflow-y-auto p-1.5 outline-none"
            >
              {rows.map((row, i) => {
                if (row.kind === "none") {
                  const isSel = !selected;
                  return (
                    <React.Fragment key="none">
                      <div
                        role="option"
                        aria-selected={isSel}
                        data-slot="project-picker-none"
                        data-index={i}
                        onMouseMove={() => active !== i && setActive(i)}
                        onMouseDown={(e) => e.preventDefault()}
                        onClick={() => pickRow(row)}
                        className={cn(
                          "flex min-h-8 cursor-pointer items-center gap-2 rounded-md px-2 py-1 text-caption transition-colors select-none max-sm:min-h-11",
                          active === i
                            ? "bg-popover-hover text-foreground"
                            : "text-muted-foreground-1",
                        )}
                      >
                        <Folder
                          aria-hidden="true"
                          className="size-3.5 shrink-0 text-muted-foreground-2"
                        />
                        <span className="min-w-0 flex-1 truncate text-[12.5px]">
                          {noneLabel}
                        </span>
                        <span className="flex size-5 shrink-0 items-center justify-center">
                          <Check
                            aria-hidden="true"
                            className={cn(
                              "size-3.5 text-foreground",
                              isSel ? "opacity-100" : "opacity-0",
                            )}
                          />
                        </span>
                      </div>
                      {hasProjectRows && (
                        <div className="-mx-1.5 my-1 h-[0.5px] bg-border-1" />
                      )}
                    </React.Fragment>
                  );
                }

                return (
                  <ProjectPickerRow
                    key={row.project.id}
                    project={row.project}
                    selected={selected?.id === row.project.id}
                    active={active === i}
                    secondary={row.secondary}
                    unavailableReason={row.unavailableReason}
                    index={i}
                    onSelect={() => pickRow(row)}
                    onHover={setActive}
                  />
                );
              })}

              {!hasProjectRows && (!hasNoneRow || query.trim()) && (
                <div className="px-2 py-3 text-center text-caption text-muted-foreground-2">
                  No projects found
                </div>
              )}
            </div>
          </AutoHeight>

          {onAddProject && (
            <div className="border-t-[0.5px] border-border-1 p-1.5">
              <Pressable
                type="button"
                data-action="add-project"
                onClick={() => {
                  handleOpenChange(false);
                  onAddProject();
                }}
                className="flex min-h-8 w-full cursor-pointer items-center gap-2 rounded-md px-2 text-caption font-medium text-foreground/90 transition-colors outline-none hover:bg-popover-hover hover:text-foreground focus-visible:bg-popover-hover max-sm:min-h-10"
              >
                <Plus
                  aria-hidden="true"
                  className="size-3.5 shrink-0 text-muted-foreground-1"
                />
                <span>Add project</span>
              </Pressable>
            </div>
          )}
        </PopoverContent>
      </Popover>
    </div>
  );
}
