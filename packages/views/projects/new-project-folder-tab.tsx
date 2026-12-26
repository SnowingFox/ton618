import * as React from "react";
import { ArrowUpLeft, Check, ChevronDown, ChevronRight, Folder } from "lucide-react";
import { useTargetDirs, type DirEntry, type ExecutionTarget } from "@ton618/core";
import { Button, DotGridLoader, DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger, Input, Pressable, cn } from "@ton618/ui";
import { DevboxKindIcon } from "../devboxes/devbox-kind-icon";
import { getDevboxKind } from "../devboxes/devbox-utils";
import { useNavigation } from "../navigation";
import { useDebouncedValue } from "./combobox";
import { asDir, filterFolders, homeFromEntries, parentDir, splitBrowseInput } from "./new-project-model";
import { ROW, SkeletonRows, StatusDot, useCursor, useScrollActive } from "./new-project-palette";
import { NewProjectFooter, TAB_BODY, TabAction, TabSkeleton, useSkeletonCount } from "./new-project-tabs";
import { useOwnComputers } from "./own-computers";
import { folderKey } from "./project-folders-model";

/** New project → Local folder: a folder on one of the person's own computers. It runs only there, and only they see it. */
export function NewProjectFolderTab({ defaultTargetId, pending, onCreate, onLeave }: {
  defaultTargetId?: string | null;
  pending: boolean;
  onCreate: (input: { targetId: string; path: string }) => void;
  /** The way goes to another page of the app. */
  onLeave: () => void;
}): React.JSX.Element {
  const nav = useNavigation();
  const { computers, loading, failed, retry } = useOwnComputers();
  const [chosen, setChosen] = React.useState(defaultTargetId ?? undefined);
  const computer = computers.find((c) => c.id === chosen) ?? computers[0];
  if (loading) return <TabSkeleton />;
  if (failed) return <TabAction><Button variant="outline" size="sm" onClick={retry}>Try again</Button></TabAction>;
  if (!computer) {
    return (
      <TabAction>
        <Button variant="primary" size="sm" onClick={() => { onLeave(); nav.push("/devices"); }}>Add a device</Button>
      </TabAction>
    );
  }
  return <Folders key={computer.id} computer={computer} computers={computers} pending={pending} onComputer={setChosen} onCreate={(path) => onCreate({ targetId: computer.id, path })} />;
}

function Folders({ computer, computers, pending, onComputer, onCreate }: {
  computer: ExecutionTarget;
  computers: readonly ExecutionTarget[];
  pending: boolean;
  onComputer: (id: string) => void;
  onCreate: (path: string) => void;
}): React.JSX.Element {
  const [input, setInput] = React.useState("~/");
  const [home, setHome] = React.useState<string>();
  const { dir, filter } = splitBrowseInput(input);
  const asked = useDebouncedValue(dir, 120);
  const online = computer.status === "online";
  const list = useTargetDirs(computer.id, asked, 100, { enabled: online, staleTime: 15_000, retry: false });
  React.useEffect(() => {
    if (asked === "~/" && list.data && !home) setHome(homeFromEntries(list.data));
  }, [asked, list.data, home]);
  const rows = React.useMemo(() => filterFolders((list.data ?? []).filter((e) => !e.name.startsWith(".")), filter), [list.data, filter]);
  // The folder that is open, for somebody who went into a repository or pasted its path.
  const here = dir.replace(/\/+$/, "");
  const inside = useTargetDirs(computer.id, here, 25, { enabled: online && here !== "" && here !== "~", staleTime: 15_000, retry: false });
  const opened = inside.data?.find((e) => e.isGitRepo && folderKey(e.path, home) === folderKey(here, home));
  const cursor = useCursor(rows.length, `${dir}\u0000${filter}`);
  const [moved, setMoved] = React.useState(false);
  React.useEffect(() => setMoved(false), [dir, filter]);
  const active = opened && !moved && !filter ? -1 : cursor.active;
  const listRef = React.useRef<HTMLDivElement>(null);
  useScrollActive(listRef, active);
  const waits = online && (list.isPending || asked !== dir);
  const offline = !online || (list.error as { status?: number } | null)?.status === 503;
  const skeletons = useSkeletonCount(!waits && !offline && !list.isError, rows.length);
  const row = waits || offline ? undefined : rows[active];
  const picked = offline || waits ? undefined : active < 0 ? opened : row;
  const up = parentDir(dir, home);
  const open = (to: DirEntry | undefined) => to && !pending && setInput(asDir(home && to.path.startsWith(`${home}/`) ? `~${to.path.slice(home.length)}` : to.path));
  const choose = (i: number) => {
    setMoved(true);
    cursor.setActive(i);
  };
  const create = () => picked?.isGitRepo && !pending && onCreate(picked.path);
  const keys = (e: React.KeyboardEvent<HTMLInputElement>) => {
    const atEnd = e.currentTarget.selectionStart === input.length;
    if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      if (active < 0) choose(e.key === "ArrowDown" ? 0 : rows.length - 1);
      else cursor.move(e.key === "ArrowDown" ? 1 : -1);
    } else if (e.key === "ArrowRight" && atEnd && row) open(row);
    else if (e.key === "Backspace" && atEnd && !filter && up) setInput(up);
    else if (e.key === "Enter" && !e.nativeEvent.isComposing) (picked && !picked.isGitRepo ? open(picked) : create());
    else return;
    e.preventDefault();
  };
  return (
    <>
      <div className="flex h-10 shrink-0 items-center gap-2 px-3 max-sm:h-12">
        <DropdownMenu>
          <DropdownMenuTrigger render={<Pressable aria-label="Computer" disabled={pending} className={cn("inline-flex h-7 max-w-[60%] shrink-0 items-center gap-2 rounded-md px-1.5 text-label outline-none hover:bg-secondary focus-visible:bg-secondary", offline ? "text-muted-foreground-3" : "text-foreground")} />}>
            <DevboxKindIcon kind={getDevboxKind(computer)} className="size-4 shrink-0 text-muted-foreground-2" />
            <span className="truncate">{computer.name}</span>
            <StatusDot online={!offline} />
            {offline && <span className="text-caption">Offline</span>}
            {computers.length > 1 && <ChevronDown className="size-3.5 shrink-0 text-muted-foreground-3" />}
          </DropdownMenuTrigger>
          {computers.length > 1 && (
            <DropdownMenuContent align="start" className="min-w-56 flat-overlay">
              {computers.map((c) => (
                <DropdownMenuItem key={c.id} onClick={() => onComputer(c.id)}>
                  <DevboxKindIcon kind={getDevboxKind(c)} />
                  <span className="min-w-0 flex-1 truncate">{c.name}</span>
                  {c.status === "online" ? <StatusDot online /> : <span className="text-caption text-muted-foreground-3">Offline</span>}
                  <Check className={cn("size-3.5", c.id !== computer.id && "opacity-0")} />
                </DropdownMenuItem>
              ))}
            </DropdownMenuContent>
          )}
        </DropdownMenu>
        <Input autoFocus value={input} readOnly={pending || offline} onChange={(e) => setInput(e.target.value)} onKeyDown={keys} aria-label={`Folder on ${computer.name}`}
          autoComplete="off" autoCapitalize="none" autoCorrect="off" spellCheck={false}
          className="h-7 min-w-0 flex-1 border-0 bg-transparent px-0 text-right text-caption text-muted-foreground-2 shadow-none focus-visible:border-0 focus-visible:ring-0 max-sm:text-[16px]" />
        <Button variant="ghost" size="icon-xs" aria-label="Folder above" title="Folder above" disabled={!up || pending || offline} onClick={() => up && setInput(up)}><ArrowUpLeft /></Button>
      </div>
      <div ref={listRef} role="listbox" aria-label="Folders" className={TAB_BODY}>
        {offline ? null : waits ? (
          <SkeletonRows count={skeletons} trailing={false} />
        ) : list.isError ? (
          <div className="flex flex-1 items-center justify-center"><Button variant="outline" size="sm" onClick={() => void list.refetch()}>Try again</Button></div>
        ) : rows.length === 0 ? (
          <p className="px-3 py-4 text-caption text-muted-foreground-2">No folders</p>
        ) : (
          rows.map((row, i) => (
            // Only a Git repository can be a project. Every other folder leads further down: a click opens it, its arrow is always there.
            <div key={row.path} role="option" aria-selected={active === i} data-index={i}
              onClick={(e) => (row.isGitRepo ? !pending && choose(i) : e.detail < 2 && open(row))} onDoubleClick={() => row.isGitRepo && open(row)}
              className={cn(ROW, "group shrink-0", active === i ? "bg-popover-hover" : "hover:bg-row-hover")}>
              <Folder className="size-4 shrink-0 text-muted-foreground-2" />
              <span className="min-w-0 flex-1 truncate text-foreground">{row.name}</span>
              <Pressable aria-label={`Open ${row.name}`} tabIndex={-1} onClick={(e) => { e.stopPropagation(); open(row); }}
                className={cn("grid size-7 shrink-0 place-items-center rounded-md text-muted-foreground-3 hover:bg-secondary hover:text-foreground max-sm:size-9", row.isGitRepo && "opacity-0 group-hover:opacity-100 pointer-coarse:hidden")}>
                <ChevronRight className="size-3.5" />
              </Pressable>
            </div>
          ))
        )}
      </div>
      <NewProjectFooter>
        <Button variant="primary" size="sm" disabled={!picked?.isGitRepo || pending} title={picked && !picked.isGitRepo ? "Not a Git repository" : undefined} onClick={create}>
          {pending && <DotGridLoader size={9} label="Creating project" />}
          Create
        </Button>
      </NewProjectFooter>
    </>
  );
}
