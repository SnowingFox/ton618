import * as React from "react";
import { Check, ChevronDown, Folder, FolderGit2, Plus, Search, Settings2 } from "lucide-react";
import type { Project } from "@ton618/core";
import { AutoHeight, Popover, PopoverContent, PopoverTrigger, Skeleton, cn } from "@ton618/ui";
import { filterProjects, locationOnTarget } from "./new-project-model";

/*
 * Composer project picker (TON-161): search, the list, No project, then New project and
 * Manage projects. Typing filters, ↑↓ move, ↵ picks, Esc closes.
 */

type Row =
  | { kind: "project"; project: Project }
  | { kind: "none" }
  | { kind: "new" }
  | { kind: "manage" };

export interface ComposerProjectPickerProps {
  projects: readonly Project[];
  selected: Project | null;
  /** The picked project isn't in the list: not loaded yet, or not there any more. */
  unknown?: "loading" | "gone";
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
  activeTargetId,
  activeTargetName,
  onSelect,
  onNew,
  onManage,
  className,
}: ComposerProjectPickerProps): React.JSX.Element {
  const [open, setOpen] = React.useState(false);
  const [query, setQuery] = React.useState("");
  const [active, setActive] = React.useState(0);
  const listRef = React.useRef<HTMLDivElement>(null);

  const matches = React.useMemo(() => filterProjects(projects, query), [projects, query]);
  const rows = React.useMemo<Row[]>(
    () => [
      ...matches.map((project) => ({ kind: "project" as const, project })),
      ...(query.trim() ? [] : [{ kind: "none" as const }]),
      { kind: "new" as const },
      { kind: "manage" as const },
    ],
    [matches, query],
  );

  React.useEffect(() => {
    if (!open) return;
    setQuery("");
    const idx = selected ? projects.findIndex((p) => p.id === selected.id) : -1;
    setActive(idx >= 0 ? idx : projects.length);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open]);
  React.useEffect(() => {
    if (query) setActive(0);
  }, [query]);
  React.useEffect(() => {
    listRef.current?.querySelector<HTMLElement>(`[data-index="${active}"]`)?.scrollIntoView({ block: "nearest" });
  }, [active]);

  const run = (row: Row | undefined) => {
    if (!row) return;
    setOpen(false);
    if (row.kind === "project") onSelect(row.project);
    else if (row.kind === "none") onSelect(null);
    else if (row.kind === "new") onNew();
    else onManage();
  };

  const onKeyDown = (e: React.KeyboardEvent<HTMLInputElement>) => {
    if (e.key === "ArrowDown") {
      e.preventDefault();
      setActive((a) => (a + 1) % rows.length);
    } else if (e.key === "ArrowUp") {
      e.preventDefault();
      setActive((a) => (a - 1 + rows.length) % rows.length);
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
        "flex min-h-8 cursor-pointer items-center gap-2 rounded-md px-2 text-caption select-none max-sm:min-h-11",
        active === index ? "bg-popover-hover text-foreground" : "text-foreground/90",
        extra,
      )}
    >
      {content}
    </div>
  );

  const projectRows = rows.filter((r) => r.kind === "project").length;

  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger
        render={
          <button
            type="button"
            data-slot="project-select"
            className={cn(
              "inline-flex h-7 max-w-[165px] cursor-pointer items-center gap-1.5 rounded-md px-2 text-caption font-medium text-foreground/90 transition-colors outline-none hover:bg-secondary hover:text-foreground aria-expanded:bg-secondary sm:max-w-[220px]",
              className,
            )}
          />
        }
      >
        {selected ? (
          <FolderGit2 className="size-3.5 shrink-0 text-muted-foreground-1" />
        ) : (
          <Folder className="size-3.5 shrink-0 text-muted-foreground-1" />
        )}
        {unknown === "loading" ? (
          <Skeleton className="h-3.5 w-16" />
        ) : (
          <span className="truncate">{selected ? selected.name : unknown ? "Pick a project" : "No project"}</span>
        )}
        <ChevronDown className="size-3 shrink-0 text-muted-foreground-2" />
      </PopoverTrigger>
      <PopoverContent data-slot="composer-project-picker" align="start" sideOffset={6} className="w-72 gap-0 overflow-hidden p-0" initialFocus={false}>
        <div className="flex h-9 items-center gap-2 border-b-[0.5px] border-border-1 px-2.5">
          <Search className="size-3.5 shrink-0 text-muted-foreground-2" />
          <input
            autoFocus
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            onKeyDown={onKeyDown}
            placeholder="Search projects"
            aria-label="Search projects"
            autoComplete="off"
            spellCheck={false}
            className="h-full min-w-0 flex-1 bg-transparent text-caption text-foreground outline-none placeholder:text-muted-foreground-2 max-sm:text-[16px]"
          />
        </div>
        <AutoHeight>
          <div ref={listRef} role="listbox" aria-label="Projects" className="no-scrollbar flex max-h-[min(320px,50dvh)] flex-col overflow-y-auto p-1">
            {projectRows === 0 && (
              <div className="px-2 py-3 text-center text-caption text-muted-foreground-2">No projects found</div>
            )}
            {rows.map((row, i) => {
              if (row.kind === "project") {
                const here = locationOnTarget(row.project, activeTargetId);
                return item(
                  i,
                  <>
                    <FolderGit2 className="size-3.5 shrink-0 text-muted-foreground-2" />
                    <span className="min-w-0 flex-1 truncate">{row.project.name}</span>
                    {here && activeTargetName && (
                      <span className="max-w-[45%] shrink-0 truncate text-micro text-muted-foreground-3">on {activeTargetName}</span>
                    )}
                    <Check className={cn("size-3.5 shrink-0", selected?.id === row.project.id ? "opacity-100" : "opacity-0")} />
                  </>,
                );
              }
              if (row.kind === "none") {
                return (
                  <React.Fragment key="none">
                    {projectRows > 0 && <div className="-mx-1 my-1 h-px bg-border-1" />}
                    {item(
                      i,
                      <>
                        <Folder className="size-3.5 shrink-0 text-muted-foreground-2" />
                        <span className="min-w-0 flex-1 truncate">No project</span>
                        <Check className={cn("size-3.5 shrink-0", !selected ? "opacity-100" : "opacity-0")} />
                      </>,
                    )}
                  </React.Fragment>
                );
              }
              if (row.kind === "new") {
                return (
                  <React.Fragment key="new">
                    <div className="-mx-1 my-1 h-px bg-border-1" />
                    {item(
                      i,
                      <>
                        <Plus className="size-3.5 shrink-0 text-muted-foreground-2" />
                        <span>New project</span>
                      </>,
                    )}
                  </React.Fragment>
                );
              }
              return item(
                i,
                <>
                  <Settings2 className="size-3.5 shrink-0 text-muted-foreground-2" />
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
