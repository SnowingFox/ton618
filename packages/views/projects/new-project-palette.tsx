import * as React from "react";
import type { ExecutionTarget } from "@ton618/core";
import { DotGridLoader, Input, Kbd, Pressable, Skeleton, cn } from "@ton618/ui";
import { basenameOfPath, type NewProjectSource } from "./new-project-model";

/** ton618's own clones on a device live here (TON-77); ~ is expanded on the device. */
export const WORKBENCH_ROOT = "~/.ton618/workbench";

/** Where a GitHub project runs: "cloud" (any cloud machine; nothing to clone now) or a device. */
export const CLOUD_PROJECT_TARGET = "cloud";

export function basenameOf(path: string): string {
  return basenameOfPath(path);
}

/**
 * Where a repository is cloned on the chosen device: ~/.ton618/workbench/<owner>/<repo>
 * (a docker target keeps /workspace/<repo>).
 */
export function defaultCloneDir(
  target: Pick<ExecutionTarget, "kind" | "defaultCwd" | "env"> | undefined,
  repo: string | { owner?: string; name: string },
): string {
  const name = typeof repo === "string" ? repo : repo.name;
  const owner = typeof repo === "string" ? "" : (repo.owner ?? "");
  if (target?.kind === "docker") return `/workspace/${name}`;
  return owner ? `${WORKBENCH_ROOT}/${owner}/${name}` : `${WORKBENCH_ROOT}/${name}`;
}

export interface NewProjectDraft {
  source: NewProjectSource;
  /** GitHub repo (owner/name + clone URL). */
  repo?: {
    owner: string;
    name: string;
    fullName: string;
    cloneUrl: string;
    defaultBranch?: string;
  };
  /** "cloud" or a target id. */
  targetId?: string;
  /** Folder on the machine (folder source), clone dir (repos), new dir (empty). */
  path?: string;
  name: string;
  nameTouched: boolean;
  branch?: string;
  /** Folder source (TON-194): the picked folders in order; path is the first (the primary). */
  folders?: string[];
}

/** What a draft makes the project from, whichever source it came through. */
export function draftKind(draft: NewProjectDraft): "repo" | "folder" | "empty" {
  if (draft.repo) return "repo";
  return draft.path ? "folder" : "empty";
}

/** A new choice of what the project is made from. Nothing of an earlier one stays, only a name that the person typed. */
export function choose(
  draft: NewProjectDraft,
  choice: Pick<NewProjectDraft, "repo" | "targetId" | "path" | "folders" | "branch">,
  name = "",
): NewProjectDraft {
  const { source, nameTouched } = draft;
  return { source, nameTouched, name: nameTouched ? draft.name : name, ...choice };
}

export const EMPTY_DRAFT: NewProjectDraft = {
  source: "github",
  name: "",
  nameTouched: false,
};

export const ROW =
  "flex min-h-10 w-full min-w-0 cursor-pointer items-center gap-3 rounded-lg px-3 text-left text-label outline-none select-none max-sm:min-h-11";

export function useCursor(count: number, resetKey: unknown) {
  const [active, setActive] = React.useState(0);
  const [shownFor, setShownFor] = React.useState(resetKey);
  // Together with the new list, not in an effect after it: an Enter in between would take the row
  // of the new list that has the old one's number, so perhaps somebody else's repository.
  if (shownFor !== resetKey) {
    setShownFor(resetKey);
    setActive(0);
  }
  React.useEffect(() => {
    if (active > count - 1) setActive(Math.max(0, count - 1));
  }, [active, count]);
  const move = (delta: number) => {
    if (count > 0) setActive((a) => (a + delta + count) % count);
  };
  return { active, setActive, move };
}

export function useScrollActive(
  listRef: React.RefObject<HTMLElement | null>,
  active: number,
) {
  React.useEffect(() => {
    listRef.current
      ?.querySelector<HTMLElement>(`[data-index="${active}"]`)
      ?.scrollIntoView({ block: "nearest" });
  }, [listRef, active]);
}

export function PaletteInput({
  icon,
  trailing,
  className,
  ...props
}: React.ComponentProps<"input"> & { icon?: React.ReactNode; trailing?: React.ReactNode }): React.JSX.Element {
  return (
    <div className="flex h-12 shrink-0 items-center gap-2.5 border-b-[0.5px] border-border-1 px-4 max-sm:pt-[env(safe-area-inset-top)]">
      {icon}
      <Input
        autoFocus
        autoComplete="off"
        autoCapitalize="none"
        autoCorrect="off"
        spellCheck={false}
        {...props}
        className={cn(
          "h-full min-w-0 flex-1 rounded-none border-0 bg-transparent px-0 py-0 text-body text-foreground shadow-none outline-none focus-visible:border-0 focus-visible:shadow-none focus-visible:ring-0 placeholder:text-muted-foreground-2 max-sm:text-[16px]",
          className,
        )}
      />
      {trailing}
    </div>
  );
}

export function SectionLabel({
  children,
}: {
  children: React.ReactNode;
}): React.JSX.Element {
  return (
    <div className="px-3 pt-2.5 pb-1 text-caption text-muted-foreground-2">
      {children}
    </div>
  );
}

export function Hint({
  keys,
  label,
}: {
  keys: string;
  label: string;
}): React.JSX.Element {
  return (
    <span className="inline-flex items-center gap-1.5">
      <Kbd>{keys}</Kbd>
      <span>{label}</span>
    </span>
  );
}

export function PaletteFooter({
  hints,
  action,
  bare,
  start,
}: {
  hints: readonly { keys: string; label: string }[];
  action?: React.ReactNode;
  /** Only the hints and action, for a footer that holds more (Add a device's scope). */
  bare?: boolean;
  /** At the left end: who the project is for. */
  start?: React.ReactNode;
}): React.JSX.Element {
  if (bare) {
    return (
      <span className="flex items-center gap-4 max-sm:w-full">
        <span className="flex items-center gap-4 max-sm:hidden">
          {hints.map((h) => (
            <Hint key={h.label} {...h} />
          ))}
        </span>
        {action}
      </span>
    );
  }
  return (
    <div className={cn("flex h-11 shrink-0 items-center justify-end gap-4 border-t-[0.5px] border-border-1 px-4 text-caption text-muted-foreground-2 max-sm:h-auto max-sm:py-3 max-sm:pb-[max(0.75rem,env(safe-area-inset-bottom))]", start && "max-sm:flex-wrap")}>
      {/* Takes the room that is left, so the action's label isn't cut for it. */}
      {start && <span className="flex min-w-min flex-[1_1_min-content] max-sm:basis-full">{start}</span>}
      <span className="flex items-center gap-4 max-sm:hidden">
        {hints.map((h) => (
          <Hint key={h.label} {...h} />
        ))}
      </span>
      {action}
    </div>
  );
}

export function PrimaryButton({
  children,
  disabled,
  pending,
  onClick,
  shortcut = "⌘↵",
  title,
}: {
  children: React.ReactNode;
  disabled?: boolean;
  pending?: boolean;
  onClick: () => void;
  shortcut?: string;
  title?: string;
}): React.JSX.Element {
  return (
    <Pressable
      type="button"
      disabled={disabled || pending}
      onClick={onClick}
      title={title}
      // Flat (owner follow-up 2): no filled black button; the action reads like the key hints,
      // in foreground text, with a hairline that shows on hover and keyboard focus.
      className="inline-flex h-7 max-w-[60%] min-w-0 cursor-pointer items-center gap-1.5 rounded-md border-[0.5px] border-transparent px-2 text-caption font-medium text-foreground transition-colors outline-none hover:border-border-2 hover:bg-row-hover focus-visible:border-border-2 focus-visible:ring-0 disabled:cursor-not-allowed disabled:opacity-40 max-sm:h-10 max-sm:max-w-none max-sm:flex-1 max-sm:justify-center max-sm:border-border-2"
    >
      {pending && <DotGridLoader size={10} label="Working" />}
      <span className="truncate">{children}</span>
      <Kbd className="max-sm:hidden">{shortcut}</Kbd>
    </Pressable>
  );
}

export function MobileBack({ onBack }: { onBack: () => void }): React.JSX.Element {
  return (
    <Pressable
      type="button"
      onClick={onBack}
      className="hidden h-10 flex-1 rounded-md border border-border-2 text-caption max-sm:inline-flex max-sm:items-center max-sm:justify-center"
    >
      Back
    </Pressable>
  );
}

export function listKeys(
  e: React.KeyboardEvent,
  cursor: { move: (d: number) => void },
  handlers: { enter?: () => void; modEnter?: () => void },
): void {
  if (e.key === "ArrowDown") {
    e.preventDefault();
    cursor.move(1);
  } else if (e.key === "ArrowUp") {
    e.preventDefault();
    cursor.move(-1);
  } else if (e.key === "Enter" && (e.metaKey || e.ctrlKey) && handlers.modEnter) {
    e.preventDefault();
    handlers.modEnter();
  } else if (e.key === "Enter" && !e.nativeEvent.isComposing && handlers.enter) {
    e.preventDefault();
    handlers.enter();
  }
}

export function StatusDot({ online }: { online: boolean }): React.JSX.Element {
  return (
    <span
      className={cn(
        "size-1.5 shrink-0 rounded-full",
        online ? "bg-success" : "bg-muted-foreground-3",
      )}
    />
  );
}

export function SkeletonRows({
  count = 4,
  trailing = true,
}: {
  count?: number;
  trailing?: boolean;
}): React.JSX.Element {
  return (
    <div aria-hidden="true" className="flex flex-col">
      {Array.from({ length: count }, (_, i) => (
        <div key={i} className={cn(ROW, "cursor-default")}>
          <Skeleton className="size-4 rounded-sm" />
          <Skeleton
            className="h-3.5"
            style={{ width: `${[38, 26, 44, 30, 34][i % 5]}%` }}
          />
          {trailing && <Skeleton className="ml-auto h-3 w-20" />}
        </div>
      ))}
    </div>
  );
}
