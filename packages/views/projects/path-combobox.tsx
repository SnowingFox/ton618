import * as React from "react";
import { ChevronRight, Folder, FolderGit2, FolderOpen, GitBranch } from "lucide-react";
import {
  usePlatform,
  useTargetDirs,
  type DirEntry,
  type ExecutionTarget,
} from "@ton618/core";
import { Button, SpinningLoader, cn } from "@ton618/ui";
import { compactPath } from "../common/format";
import { useIsPhone } from "../settings/responsive";
import {
  ComboboxFooterHints,
  ComboboxPopup,
  ComboboxSheetInput,
  useDebouncedValue,
  useListCursor,
} from "./combobox";

export interface PathComboboxProps {
  target: ExecutionTarget | undefined;
  value: string;
  onValueChange: (value: string) => void;
  /** Fired when a candidate is chosen (click / Enter). */
  onPick?: (entry: DirEntry) => void;
  id?: string;
  autoFocus?: boolean;
}

function parentLabel(path: string): string {
  const compact = compactPath(path);
  const idx = compact.lastIndexOf("/");
  return idx > 0 ? compact.slice(0, idx) : compact;
}

/**
 * Folder search on a devbox: debounced `useTargetDirs` lookups as you type, git repos
 * flagged with their current branch, ↑↓ to move, Tab to descend, Enter to pick.
 * Any typed path is accepted as-is.
 */
export function PathCombobox({
  target,
  value,
  onValueChange,
  onPick,
  id,
  autoFocus,
}: PathComboboxProps): React.JSX.Element {
  const platform = usePlatform();
  const isPhone = useIsPhone();
  const anchorRef = React.useRef<HTMLDivElement>(null);
  const inputRef = React.useRef<HTMLInputElement>(null);
  const [open, setOpen] = React.useState(false);

  const query = useDebouncedValue(value.trim(), 200);
  const dirsQuery = useTargetDirs(target?.id, query, 40, {
    enabled: open && Boolean(target?.id),
    staleTime: 15_000,
    placeholderData: (prev) => prev,
  });

  const entries = dirsQuery.data ?? [];
  const { active, setActive, move } = useListCursor(entries.length, query);

  const pick = (entry: DirEntry) => {
    onValueChange(entry.path);
    onPick?.(entry);
    setOpen(false);
  };

  const descend = (entry: DirEntry) => {
    onValueChange(`${entry.path.replace(/\/+$/, "")}/`);
    setOpen(true);
  };

  const handleKeyDown = (e: React.KeyboardEvent<HTMLInputElement>) => {
    if (e.key === "ArrowDown") {
      e.preventDefault();
      if (!open) setOpen(true);
      else move(1);
    } else if (e.key === "ArrowUp") {
      e.preventDefault();
      move(-1);
    } else if (e.key === "Enter") {
      if (open && entries[active]) {
        e.preventDefault();
        pick(entries[active]);
      } else if (open) {
        e.preventDefault();
        setOpen(false);
      }
    } else if (e.key === "Tab" && !e.shiftKey && open && entries[active]) {
      e.preventDefault();
      descend(entries[active]);
    } else if (e.key === "Escape" && open) {
      e.preventDefault();
      e.stopPropagation();
      setOpen(false);
    }
  };

  const canBrowse =
    Boolean(platform.pickDirectory) && (!target || target.kind === "local");

  const handleBrowse = async () => {
    if (!platform.pickDirectory) return;
    const picked = await platform.pickDirectory({
      defaultPath: value || target?.defaultCwd,
      title: "Select project folder",
    });
    if (picked) {
      onValueChange(picked);
      onPick?.({ path: picked, name: picked.split("/").filter(Boolean).pop() ?? picked });
    }
  };

  const loading = dirsQuery.isFetching;

  return (
    <div className="flex items-center gap-2">
      <div
        ref={anchorRef}
        className={cn(
          "flex h-[var(--h-control-base)] min-w-0 flex-1 items-center gap-2 rounded-md border border-input bg-field-bg px-2.5 transition-colors",
          "focus-within:border-ring focus-within:ring-3 focus-within:ring-ring/30",
        )}
      >
        <FolderOpen className="size-3.5 shrink-0 text-muted-foreground-2" />
        <input
          ref={inputRef}
          id={id}
          role="combobox"
          aria-expanded={open}
          aria-autocomplete="list"
          autoComplete="off"
          spellCheck={false}
          autoFocus={autoFocus}
          readOnly={isPhone}
          value={value}
          disabled={!target}
          placeholder={
            target
              ? `Search folders on ${target.name}, or type a path like ~/dev/`
              : "Choose a device above to browse its folders"
          }
          onChange={(e) => {
            onValueChange(e.target.value);
            setOpen(true);
          }}
          onFocus={() => setOpen(true)}
          onClick={() => setOpen(true)}
          onKeyDown={handleKeyDown}
          className="h-full min-w-0 flex-1 bg-transparent font-mono text-caption text-foreground outline-none placeholder:font-sans placeholder:text-muted-foreground-2 disabled:cursor-not-allowed"
        />
        {loading && open && (
          <SpinningLoader size={12} className="shrink-0 text-muted-foreground-2" />
        )}
      </div>
      {canBrowse && (
        <Button type="button" variant="outline" size="sm" onClick={() => void handleBrowse()}>
          Browse…
        </Button>
      )}

      <ComboboxPopup
        open={open && Boolean(target)}
        onOpenChange={setOpen}
        anchorRef={anchorRef}
        items={entries}
        activeIndex={active}
        onActiveIndexChange={setActive}
        onSelect={pick}
        getKey={(entry) => entry.path}
        header={
          <div className="flex items-center justify-between gap-2 px-2.5 pt-2 pb-1 text-micro text-muted-foreground-2">
            <span className="truncate">
              {query
                ? `Folders matching “${query}”`
                : `Folders on ${target?.name ?? "devbox"}`}
            </span>
            <span className="shrink-0 tabular-nums">
              {entries.length > 0 ? entries.length : ""}
            </span>
          </div>
        }
        empty={
          <div className="px-2 py-6 text-center text-caption text-muted-foreground-2">
            {dirsQuery.isLoading || (loading && entries.length === 0)
              ? "Searching…"
              : dirsQuery.isError
                ? "Couldn’t list folders on this devbox. You can still type a path."
                : "No folders match. Press Enter to use the typed path."}
          </div>
        }
        footer={
          isPhone ? (
            value.trim() ? (
              <div className="border-t border-border-1 p-3">
                <Button type="button" variant="outline" className="h-10 w-full justify-start gap-2" onClick={() => setOpen(false)}>
                  <FolderOpen className="size-4 shrink-0 text-muted-foreground-2" />
                  <span className="min-w-0 truncate font-mono text-caption">Use {compactPath(value.trim())}</span>
                </Button>
              </div>
            ) : undefined
          ) : (
            <ComboboxFooterHints
              hints={[
                { keys: "↑↓", label: "Move" },
                { keys: "Tab", label: "Open folder" },
                { keys: "↵", label: "Select" },
              ]}
            />
          )
        }
        phone={{
          title: target ? `Folder on ${target.name}` : "Project folder",
          input: (
            <ComboboxSheetInput
              value={value}
              onChange={(e) => onValueChange(e.target.value)}
              onKeyDown={handleKeyDown}
              placeholder="Search or type a path like ~/dev/"
              className="font-mono"
              icon={<FolderOpen className="size-4 shrink-0 text-muted-foreground-2" />}
              trailing={loading ? <SpinningLoader size={13} className="shrink-0 text-muted-foreground-2" /> : undefined}
            />
          ),
        }}
        renderItem={(entry, { active: isActive }) => (
          <>
            {entry.isGitRepo ? (
              <FolderGit2
                className={cn(
                  "size-3.5 shrink-0",
                  isActive ? "text-foreground" : "text-muted-foreground-1",
                )}
              />
            ) : (
              <Folder className="size-3.5 shrink-0 text-muted-foreground-2" />
            )}
            <span className="shrink-0 truncate font-medium">{entry.name}</span>
            <span className="min-w-0 flex-1 truncate font-mono text-micro text-muted-foreground-3">
              {parentLabel(entry.path)}
            </span>
            {entry.isGitRepo && (
              <span className="inline-flex max-w-[40%] shrink-0 items-center gap-1 rounded border border-border-1 bg-section px-1.5 py-px font-mono text-[10.5px] text-muted-foreground-1">
                <GitBranch className="size-2.5 shrink-0" />
                <span className="truncate">{entry.branch || "git"}</span>
              </span>
            )}
            {isPhone && (
              <button
                type="button"
                aria-label={`Open ${entry.name}`}
                onClick={(e) => {
                  e.stopPropagation();
                  descend(entry);
                }}
                className="-mr-1 flex size-9 shrink-0 items-center justify-center rounded-md text-muted-foreground-2 active:bg-secondary"
              >
                <ChevronRight className="size-4" />
              </button>
            )}
          </>
        )}
      />
    </div>
  );
}
