import * as React from "react";
import { Folder, GitBranch, Monitor, Plus } from "lucide-react";
import type { ExecutionTarget } from "@ton618/core";
import { DotGridLoader, Kbd, Pressable, Skeleton, cn } from "@ton618/ui";
import { compactPath } from "../common/format";
import { DevboxKindIcon } from "../devboxes/devbox-kind-icon";
import { getDevboxKind } from "../devboxes/devbox-utils";
import { basenameOfPath, emptyProjectDir } from "./new-project-model";
import {
  MobileBack,
  PaletteFooter,
  PaletteInput,
  PrimaryButton,
  ROW,
  SectionLabel,
  SkeletonRows,
  draftKind,
  listKeys,
  useCursor,
  type NewProjectDraft,
} from "./new-project-palette";
import { useDraftBranches } from "./project-sources";

/* -------------------------------------------------------------------------- */
/* Clone to (add a machine to a repo project)                                  */
/* -------------------------------------------------------------------------- */

export function CloneToStep({
  projectName,
  target,
  path,
  pending,
  onPathChange,
  onSubmit,
  onBack,
}: {
  projectName: string;
  target: ExecutionTarget | undefined;
  path: string;
  pending: boolean;
  onPathChange: (p: string) => void;
  onSubmit: () => void;
  onBack: () => void;
}): React.JSX.Element {
  return (
    <>
      <PaletteInput
        icon={<Folder className="size-4 shrink-0 text-muted-foreground-2" />}
        value={path}
        readOnly={pending}
        onChange={(e) => onPathChange(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === "Enter" && !e.nativeEvent.isComposing) {
            e.preventDefault();
            onSubmit();
          }
        }}
        aria-label="Clone into"
        className="font-mono text-label"
      />
      <div className="flex flex-col p-1.5">
        <Pressable
          type="button"
          onClick={onSubmit}
          disabled={pending || !path.trim()}
          className={cn(ROW, "bg-popover-hover")}
        >
          {pending ? (
            <DotGridLoader size={12} label="Cloning project" className="shrink-0" />
          ) : (
            <Plus className="size-4 shrink-0 text-muted-foreground-1" />
          )}
          <span className="min-w-0 flex-1 truncate text-foreground">
            Clone {projectName} here
          </span>
          <span className="shrink-0 truncate text-caption text-muted-foreground-2">
            {target?.name ?? "Machine"} · {compactPath(path)}
          </span>
          <Kbd>↵</Kbd>
        </Pressable>
        <div className="px-3 py-2 text-caption text-muted-foreground-2">
          An existing clone at this path is reused.
        </div>
      </div>
      <PaletteFooter
        hints={[
          { keys: "↵", label: "Clone" },
          { keys: "Esc", label: "Back" },
        ]}
        action={<MobileBack onBack={onBack} />}
      />
    </>
  );
}

/* -------------------------------------------------------------------------- */
/* Branch                                                                      */
/* -------------------------------------------------------------------------- */

export function BranchStep({
  draft,
  target,
  scopeBadge,
  onPick,
  onBack,
}: {
  draft: NewProjectDraft;
  target: ExecutionTarget | undefined;
  scopeBadge?: React.ReactNode;
  onPick: (branch: string) => void;
  onBack: () => void;
}): React.JSX.Element {
  const branchesQuery = useDraftBranches(draft, target);
  const [query, setQuery] = React.useState(draft.branch ?? "");
  const all = branchesQuery.data?.branches ?? [];
  const q = query.trim();
  const filtered = all
    .filter((b) => !q || b.toLowerCase().includes(q.toLowerCase()))
    .slice(0, 100);
  const items = q && !all.includes(q) ? [q, ...filtered] : filtered;
  const cursor = useCursor(items.length, query);
  return (
    <>
      <PaletteInput
        icon={<GitBranch className="size-4 shrink-0 text-muted-foreground-2" />}
        trailing={scopeBadge}
        value={query}
        onChange={(e) => setQuery(e.target.value)}
        onKeyDown={(e) =>
          listKeys(e, cursor, {
            enter: () => items[cursor.active] && onPick(items[cursor.active]!),
          })
        }
        placeholder="Default branch"
        aria-label="Default branch"
        className="font-mono text-label"
      />
      <div
        role="listbox"
        className="no-scrollbar flex max-h-[min(300px,45dvh)] flex-col overflow-y-auto p-1.5 max-sm:max-h-none max-sm:flex-1"
      >
        {branchesQuery.isPending && branchesQuery.fetchStatus !== "idle" ? (
          <SkeletonRows count={3} trailing={false} />
        ) : (
          items.map((b, i) => (
            <div
              key={b}
              role="option"
              aria-selected={cursor.active === i}
              data-index={i}
              onMouseMove={() => cursor.active !== i && cursor.setActive(i)}
              onClick={() => onPick(b)}
              className={cn(ROW, cursor.active === i && "bg-popover-hover")}
            >
              <GitBranch className="size-4 shrink-0 text-muted-foreground-2" />
              <span className="min-w-0 flex-1 truncate font-mono text-foreground">
                {b}
              </span>
              {!all.includes(b) && (
                <span className="shrink-0 text-caption text-muted-foreground-2">
                  New branch
                </span>
              )}
              {b === branchesQuery.data?.defaultBranch && (
                <span className="shrink-0 text-caption text-muted-foreground-2">
                  Default
                </span>
              )}
            </div>
          ))
        )}
      </div>
      <PaletteFooter
        hints={[
          { keys: "↵", label: "Choose" },
          { keys: "Esc", label: "Back" },
        ]}
        action={<MobileBack onBack={onBack} />}
      />
    </>
  );
}

/* -------------------------------------------------------------------------- */
/* Create sheet                                                                */
/* -------------------------------------------------------------------------- */

export function CreateStep({
  draft,
  target,
  pending,
  access,
  scopeBadge,
  canCreate = true,
  onNameChange,
  onChangeLocation,
  onChangeBranch,
  onSubmit,
  onBack,
}: {
  draft: NewProjectDraft;
  target: ExecutionTarget | undefined;
  pending: boolean;
  /** Who will see the project and where it runs (a folder on a machine). */
  access?: React.ReactNode;
  /** Quiet breadcrumb pill showing the scope chosen in Step 1. */
  scopeBadge?: React.ReactNode;
  /** False until `access` is known, or when the folder can't be added. */
  canCreate?: boolean;
  onNameChange: (name: string) => void;
  onChangeLocation: () => void;
  onChangeBranch: () => void;
  onSubmit: () => void;
  onBack: () => void;
}): React.JSX.Element {
  const branchesQuery = useDraftBranches(draft, target);
  const detected =
    branchesQuery.data?.current && branchesQuery.data.current !== "HEAD"
      ? branchesQuery.data.current
      : branchesQuery.data?.defaultBranch;
  const isRepo = draftKind(draft) === "repo";
  const hasBranches = isRepo || (branchesQuery.data?.branches.length ?? 0) > 0;
  const branch = draft.branch || detected || "";
  const path =
    draftKind(draft) === "empty"
      ? emptyProjectDir(draft.name || "project")
      : (draft.path ?? "");
  const name = draft.name.trim();
  const folders =
    draftKind(draft) === "folder" && (draft.folders?.length ?? 0) > 1
      ? draft.folders!
      : null;
  const where = folders
    ? `${target?.name ?? "Machine"} · ${folders.length} folders`
    : `${target?.name ?? "Machine"} · ${compactPath(path)}`;

  // What is being created was already sent: its settings can't be changed any more.
  const unlessPending = (run: () => void) => () => {
    if (!pending) run();
  };
  const changeLocation = unlessPending(onChangeLocation);
  const changeBranch = unlessPending(onChangeBranch);
  type Row = { id: "create" | "location" | "branch"; run: () => void };
  const rows: Row[] = [
    { id: "create", run: onSubmit },
    ...(!isRepo ? [{ id: "location" as const, run: changeLocation }] : []),
    ...(hasBranches
      ? [{ id: "branch" as const, run: changeBranch }]
      : []),
  ];
  const locationIndex = rows.findIndex((r) => r.id === "location");
  const branchIndex = rows.findIndex((r) => r.id === "branch");
  const cursor = useCursor(rows.length, `create:${isRepo}`);

  return (
    <>
      <PaletteInput
        value={draft.name}
        readOnly={pending}
        trailing={scopeBadge}
        onChange={(e) => onNameChange(e.target.value)}
        onKeyDown={(e) =>
          listKeys(e, cursor, {
            enter: () => rows[cursor.active]?.run(),
            modEnter: onSubmit,
          })
        }
        placeholder="Project name"
        aria-label="Project name"
        className="text-title-sm font-medium"
      />
      <div className="flex flex-col p-1.5">
        <div
          role="button"
          tabIndex={-1}
          data-index={0}
          onMouseMove={() => cursor.active !== 0 && cursor.setActive(0)}
          onClick={onSubmit}
          className={cn(
            ROW,
            cursor.active === 0 && "bg-popover-hover",
            (!name || pending || !canCreate) && "opacity-60",
          )}
        >
          {pending ? (
            <DotGridLoader size={12} label="Creating project" className="shrink-0" />
          ) : (
            <Plus className="size-4 shrink-0 text-muted-foreground-1" />
          )}
          <span className="min-w-0 flex-1 truncate text-foreground">
            Create {name || "project"}
          </span>
          {!isRepo && (
            draft.targetId ? (
              <span className="max-w-[50%] shrink-0 truncate text-caption text-muted-foreground-2">
                {where}
              </span>
            ) : (
              <Skeleton className="h-3 w-16" />
            )
          )}
          <Kbd>↵</Kbd>
        </div>
        {(!isRepo || hasBranches || Boolean(access)) && <SectionLabel>Settings</SectionLabel>}
        {!isRepo && locationIndex >= 0 && (
          <div
            role="button"
            tabIndex={-1}
            data-index={locationIndex}
            onMouseMove={() => cursor.active !== locationIndex && cursor.setActive(locationIndex)}
            onClick={changeLocation}
            className={cn(ROW, cursor.active === locationIndex && "bg-popover-hover", pending && "opacity-60")}
          >
            {target ? (
              <DevboxKindIcon
                kind={getDevboxKind(target)}
                className="size-4 shrink-0 text-muted-foreground-2"
              />
            ) : (
              <Monitor className="size-4 shrink-0 text-muted-foreground-2" />
            )}
            <span className="min-w-0 flex-1 truncate text-foreground">
              {folders ? "Folders" : "Location"}
            </span>
            {draft.targetId ? (
              <span className="max-w-[60%] shrink-0 truncate text-caption text-muted-foreground-2">
                {where}
              </span>
            ) : (
              <Skeleton className="h-3 w-24" />
            )}
          </div>
        )}
        {folders && (
          <div
            data-slot="create-folders"
            className="flex flex-col gap-0.5 pb-1 pl-10 pr-3"
          >
            {folders.map((f, i) => (
              <div
                key={f}
                className="flex h-6 min-w-0 items-center gap-2 text-caption"
              >
                <span className="min-w-0 truncate text-foreground">
                  {basenameOfPath(f) || f}
                </span>
                {i === 0 && (
                  <span className="shrink-0 text-micro text-muted-foreground-2">
                    Primary · working directory
                  </span>
                )}
                <span className="ml-auto min-w-0 truncate font-mono text-micro text-muted-foreground-3">
                  {compactPath(f)}
                </span>
              </div>
            ))}
          </div>
        )}
        {branchIndex >= 0 && (
          <div
            role="button"
            tabIndex={-1}
            data-index={branchIndex}
            onMouseMove={() => cursor.active !== branchIndex && cursor.setActive(branchIndex)}
            onClick={changeBranch}
            className={cn(ROW, cursor.active === branchIndex && "bg-popover-hover", pending && "opacity-60")}
          >
            <GitBranch className="size-4 shrink-0 text-muted-foreground-2" />
            <span className="min-w-0 flex-1 truncate text-foreground">
              Branch
            </span>
            {branchesQuery.isPending &&
            branchesQuery.fetchStatus !== "idle" &&
            !branch ? (
              <Skeleton className="h-3 w-16" />
            ) : (
              <span className="shrink-0 truncate font-mono text-caption text-muted-foreground-2">
                {branch || "Default"}
              </span>
            )}
          </div>
        )}
        {access}
      </div>
      <PaletteFooter
        hints={[{ keys: "Esc", label: "Back" }]}
        action={
          <>
            <MobileBack onBack={onBack} />
            <PrimaryButton
              onClick={onSubmit}
              pending={pending}
              disabled={!name || !canCreate}
            >
              Create {name || "project"}
            </PrimaryButton>
          </>
        }
      />
    </>
  );
}
