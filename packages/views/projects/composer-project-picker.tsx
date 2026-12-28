import * as React from "react";
import { Check, ChevronDown, Folder, Plus, Search, Settings2 } from "lucide-react";
import type { ExecutionTarget, Project } from "@ton618/core";
import {
  AutoHeight,
  Input,
  Popover,
  PopoverContent,
  PopoverTrigger,
  Pressable,
  Skeleton,
  cn,
} from "@ton618/ui";
import { filterProjects, locationOnTarget } from "./new-project-model";
import {
  projectScope,
  projectSecondaryContext,
  projectUnavailableReason,
} from "./project-picker-model";
import {
  ProjectKindIcon,
  ProjectPickerRow,
  ProjectScopeBadge,
} from "./project-picker-row";

/*
 * Composer project picker (TON-161, TON-594): search, the list with Personal/Workspace
 * badges and disabled+info state for unusable projects, No project, then New project and
 * Manage projects. Typing filters, ↑↓ move across enabled rows, ↵ picks, Esc closes.
 */

type Row =
  | { kind: "project"; project: Project; secondary?: string; unavailableReason?: string; disabled: boolean }
  | { kind: "none"; disabled: false }
  | { kind: "new"; disabled: false }
  | { kind: "manage"; disabled: false };

export interface ComposerProjectPickerProps {
  projects: readonly Project[];
  selected: Project | null;
  /** The picked project isn't in the list: not loaded yet, or not there any more. */
  unknown?: "loading" | "gone";
  /** Available targets for usability & machine context; undefined while still loading. */
  targets?: readonly ExecutionTarget[];
  /** Whether Cloud sandboxes are enabled on this server. */
  cloudEnabled?: boolean;
  /** The machine the composer runs on (a target id), for the muted "on <machine>" hint. */
  activeTargetId?: string;
  activeTargetName?: string;
  onSelect: (project: Project | null) => void;
  onNew: () => void;
  onManage: () => void;
  className?: string;
}

export function ComposerProjectPicker({
  projects,
  selected,
  unknown,
  targets,
  cloudEnabled,
  activeTargetId,
  activeTargetName,
  onSelect,
  onNew,
  onManage,
  className,
}: ComposerProjectPickerProps): React.JSX.Element {
  const [open, setOpen] = React.useState(false);
  const [query, setQuery] = React.useState("");
  const [shownQuery, setShownQuery] = React.useState("");
  const [active, setActive] = React.useState(0);
  const listRef = React.useRef<HTMLDivElement>(null);

  const targetsById = React.useMemo(() => {
    const map = new Map<string, ExecutionTarget>();
    for (const t of targets ?? []) map.set(t.id, t);
    return map;
  }, [targets]);

  const matches = React.useMemo(() => filterProjects(projects, query), [projects, query]);
  const rows = React.useMemo<Row[]>(
    () => [
      ...matches.map((project) => {
        const unavailableReason = projectUnavailableReason(project, {
          targets,
          cloudEnabled,
        });
        const here = locationOnTarget(project, activeTargetId);
        const secondary =
          projectSecondaryContext(project, targetsById) ??
          (here && activeTargetName ? `on ${activeTargetName}` : undefined);
        return {
          kind: "project" as const,
          project,
          secondary,
          unavailableReason,
          disabled: Boolean(unavailableReason),
        };
      }),
      ...(query.trim() ? [] : [{ kind: "none" as const, disabled: false as const }]),
      { kind: "new" as const, disabled: false as const },
      { kind: "manage" as const, disabled: false as const },
    ],
    [matches, query, targets, cloudEnabled, targetsById, activeTargetId, activeTargetName],
  );

  const firstEnabledIndex = React.useMemo(
    () => rows.findIndex((r) => !r.disabled),
    [rows],
  );

  // Reset highlight in the same render as query changes so Enter never picks a stale row.
  if (shownQuery !== query) {
    setShownQuery(query);
    setActive(firstEnabledIndex >= 0 ? firstEnabledIndex : 0);
  }

  const handleOpenChange = (nextOpen: boolean) => {
    setOpen(nextOpen);
    setQuery("");
    setShownQuery("");
    if (!nextOpen) return;
    // Compute highlight against the unfiltered list so reopening after search lands on the selected project.
    const idx = selected
      ? projects.findIndex(
          (p) =>
            p.id === selected.id &&
            !projectUnavailableReason(p, { targets, cloudEnabled }),
        )
      : -1;
    setActive(idx >= 0 ? idx : projects.length);
  };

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

  const run = (row: Row | undefined) => {
    if (!row || row.disabled) return;
    handleOpenChange(false);
    if (row.kind === "project") onSelect(row.project);
    else if (row.kind === "none") onSelect(null);
    else if (row.kind === "new") onNew();
    else onManage();
  };

  const onKeyDown = (e: React.KeyboardEvent<HTMLInputElement>) => {
    if (e.key === "ArrowDown") {
      e.preventDefault();
      move(1);
    } else if (e.key === "ArrowUp") {
      e.preventDefault();
      move(-1);
    } else if (e.key === "Enter" && !e.nativeEvent.isComposing) {
      e.preventDefault();
      run(rows[active]);
    }
  };

  const item = (index: number, content: React.ReactNode, extra?: string) => (
    <div
      key={index}
      role="option"
      aria-selected={active === index}
      data-index={index}
      onMouseMove={() => active !== index && setActive(index)}
      onMouseDown={(e) => e.preventDefault()}
      onClick={() => run(rows[index])}
      className={cn(
        "flex min-h-8 cursor-pointer items-center gap-2 rounded-md px-2 text-caption transition-colors select-none max-sm:min-h-11",
        active === index ? "bg-popover-hover text-foreground" : "text-foreground/90",
        extra,
      )}
    >
      {content}
    </div>
  );

  const projectRows = rows.filter((r) => r.kind === "project").length;

  return (
    <Popover open={open} onOpenChange={handleOpenChange}>
      <PopoverTrigger
        render={
          <Pressable
            type="button"
            role="combobox"
            aria-label="Project"
            aria-expanded={open}
            aria-haspopup="listbox"
            data-slot="project-select"
            className={cn(
              "inline-flex h-7 max-w-[230px] cursor-pointer items-center gap-1.5 rounded-md px-2 text-caption font-medium text-foreground/90 transition-colors outline-none hover:bg-secondary hover:text-foreground aria-expanded:bg-secondary sm:max-w-[260px]",
              className,
            )}
          />
        }
      >
        <ProjectKindIcon
          project={selected}
          className="text-muted-foreground-1"
        />
        {unknown === "loading" ? (
          <Skeleton className="h-3.5 w-16" />
        ) : (
          <span className="truncate">
            {selected ? selected.name : unknown ? "Pick a project" : "No project"}
          </span>
        )}
        {selected && unknown !== "loading" && (
          <ProjectScopeBadge scope={projectScope(selected)} />
        )}
        <ChevronDown className="size-3 shrink-0 text-muted-foreground-2" aria-hidden="true" />
      </PopoverTrigger>

      <PopoverContent
        data-slot="composer-project-picker"
        align="start"
        sideOffset={6}
        className="w-[312px] max-w-[calc(100vw-2rem)] gap-0 overflow-hidden p-0 flat-overlay"
        initialFocus={false}
      >
        <div className="flex h-9 items-center gap-2 border-b-[0.5px] border-border-1 px-3">
          <Search className="size-3.5 shrink-0 text-muted-foreground-2" aria-hidden="true" />
          <Input
            autoFocus
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            onKeyDown={onKeyDown}
            placeholder="Search projects"
            aria-label="Search projects"
            autoComplete="off"
            spellCheck={false}
            className="h-full min-w-0 flex-1 rounded-none border-0 bg-transparent px-0 py-0 text-caption text-foreground shadow-none outline-none placeholder:text-muted-foreground-2 focus-visible:border-0 focus-visible:ring-0 focus-visible:shadow-none max-sm:text-[16px]"
          />
        </div>
        <AutoHeight>
          <div
            ref={listRef}
            role="listbox"
            aria-label="Projects"
            className="no-scrollbar flex max-h-[min(320px,50dvh)] flex-col overflow-y-auto p-1.5"
          >
            {projectRows === 0 && (
              <div className="px-2 py-3 text-center text-caption text-muted-foreground-2">
                No projects found
              </div>
            )}
            {rows.map((row, i) => {
              if (row.kind === "project") {
                return (
                  <ProjectPickerRow
                    key={row.project.id}
                    project={row.project}
                    selected={selected?.id === row.project.id}
                    active={active === i}
                    secondary={row.secondary}
                    unavailableReason={row.unavailableReason}
                    index={i}
                    onSelect={() => run(row)}
                    onHover={setActive}
                  />
                );
              }
              if (row.kind === "none") {
                return (
                  <React.Fragment key="none">
                    {projectRows > 0 && <div className="-mx-1.5 my-1 h-[0.5px] bg-border-1" />}
                    {item(
                      i,
                      <>
                        <Folder className="size-3.5 shrink-0 text-muted-foreground-2" aria-hidden="true" />
                        <span className="min-w-0 flex-1 truncate">No project</span>
                        <span className="flex size-5 shrink-0 items-center justify-center">
                          <Check
                            aria-hidden="true"
                            className={cn("size-3.5", !selected ? "opacity-100" : "opacity-0")}
                          />
                        </span>
                      </>,
                    )}
                  </React.Fragment>
                );
              }
              if (row.kind === "new") {
                return (
                  <React.Fragment key="new">
                    <div className="-mx-1.5 my-1 h-[0.5px] bg-border-1" />
                    {item(
                      i,
                      <>
                        <Plus className="size-3.5 shrink-0 text-muted-foreground-2" aria-hidden="true" />
                        <span>New project</span>
                      </>,
                    )}
                  </React.Fragment>
                );
              }
              return item(
                i,
                <>
                  <Settings2 className="size-3.5 shrink-0 text-muted-foreground-2" aria-hidden="true" />
                  <span>Manage projects</span>
                </>,
              );
            })}
          </div>
        </AutoHeight>
      </PopoverContent>
    </Popover>
  );
}
