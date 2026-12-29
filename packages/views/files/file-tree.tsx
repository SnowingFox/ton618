import * as React from "react";
import { MoreHorizontal } from "lucide-react";
import { Button, ContextMenu, ContextMenuContent, ContextMenuTrigger, Input, Skeleton, cn } from "@ton618/ui";
import { FileName } from "../common/file-name";
import { useIsPhone, useMediaQuery } from "../settings/responsive";
import { gitStatusMeta } from "../thread/workspace-files-availability";
import { TreeItemIcon } from "./tree-item-icon";
import { treeKeyMove, treeRowKey, type TreeItem, type TreeRow } from "./tree-rows-model";
import { useRowWindow } from "./use-row-window";
import type { useTreeDrop } from "./use-tree-drop";

const ROW = 28;
const TOUCH_ROW = 38;

export interface FileTreeProps {
  label: string;
  rows: readonly TreeRow[];
  /** The box that scrolls; several trees can share one. */
  scroller: React.RefObject<HTMLElement | null>;
  /** The file that is open. */
  selected?: string | null;
  /** A row that should come into view, once for each object. */
  show?: { path: string } | null;
  onToggle: (path: string) => void;
  /** `keep` for a double click: the file gets a tab that stays. */
  onOpen: (path: string, keep: boolean) => void;
  /** The items of a row's menu. Without any the row has no menu. */
  menu?: (item: TreeItem) => React.ReactNode;
  /** The row whose name is being typed. */
  renaming?: string | null;
  /** The typed name, or null when it was given up. */
  onNamed?: (name: string | null, row: { path?: string; parent: string }) => void;
  drop?: ReturnType<typeof useTreeDrop>;
}

/** Hairlines that lead down from the folders a row is in. */
function Guides({ depth }: { depth: number }) {
  return Array.from({ length: depth }, (_, i) => (
    <span key={i} aria-hidden="true" className="flex w-4 shrink-0 justify-center self-stretch pr-0.5">
      <span className="w-px bg-border-1" />
    </span>
  ));
}

/** A name being typed. Enter and leaving the field keep it, Escape gives it up. */
function NameField({ initial, label, onDone }: { initial: string; label: string; onDone: (name: string | null) => void }) {
  const done = React.useRef(false);
  const finish = (name: string | null) => {
    if (done.current) return;
    done.current = true;
    const clean = name?.trim().replace(/\//g, "") ?? "";
    onDone(clean && clean !== initial ? clean : null);
  };
  const input = React.useRef<HTMLInputElement>(null);
  React.useEffect(() => {
    const el = input.current;
    if (!el) return;
    el.focus();
    const dot = initial.lastIndexOf(".");
    el.setSelectionRange(0, dot > 0 ? dot : initial.length);
  }, [initial]);
  return (
    <Input
      ref={input}
      aria-label={label}
      defaultValue={initial}
      spellCheck={false}
      onClick={(e) => e.stopPropagation()}
      onDoubleClick={(e) => e.stopPropagation()}
      onBlur={(e) => finish(e.currentTarget.value)}
      onKeyDown={(e) => {
        e.stopPropagation();
        if (e.nativeEvent.isComposing) return;
        if (e.key === "Enter") finish(e.currentTarget.value);
        if (e.key === "Escape") finish(null);
      }}
      className="h-6 min-w-0 flex-1 rounded-[4px] px-1.5 text-[12.5px] max-sm:h-8 max-sm:text-base"
    />
  );
}

/**
 * The tree of Files and of Drive (TON-623). Only the rows in view are drawn, so a folder of
 * thousands scrolls like a small one. One Tab stop; the arrows, Home and End move in it, Enter opens.
 */
export function FileTree({ label, rows, scroller, selected, show, onToggle, onOpen, menu, renaming, onNamed, drop }: FileTreeProps): React.JSX.Element {
  const rowHeight = useIsPhone() ? TOUCH_ROW : ROW;
  const list = React.useRef<HTMLDivElement>(null);
  const [from, to] = useRowWindow(scroller, list, rows.length, rowHeight);
  const [focused, setFocused] = React.useState<string | null>(null);
  const [menuFor, setMenuFor] = React.useState<TreeItem | null>(null);
  /** The row under the pointer or finger when a menu may open; it stays the one the focus returns to. */
  const pressed = React.useRef<TreeItem | null>(null);
  const coarse = useMediaQuery("(pointer: coarse)");
  /** The row that takes the focus once it is drawn. */
  const pending = React.useRef<string | null>(null);

  const indexOf = (path: string | null | undefined) => (path ? rows.findIndex((r) => r.type === "item" && r.path === path) : -1);
  const first = rows.findIndex((r) => r.type === "item");
  const stop = [indexOf(focused), indexOf(selected), first].find((i) => i !== -1) ?? -1;
  // The Tab stop stays drawn also out of view: it can hold the focus.
  const drawn = Array.from({ length: Math.max(0, to - from) }, (_, i) => from + i);
  // So does a name that is being typed.
  const draftAt = rows.findIndex((r) => r.type === "draft");
  for (const index of new Set([stop, draftAt, indexOf(renaming)])) if (index !== -1 && (index < from || index >= to)) drawn.push(index);

  const reveal = React.useCallback((index: number) => {
    const [box, el] = [scroller.current, list.current];
    if (!box || !el) return;
    const top = el.getBoundingClientRect().top - box.getBoundingClientRect().top + index * rowHeight;
    if (top < 0) box.scrollTop += top - 8;
    else if (top + rowHeight > box.clientHeight) box.scrollTop += top + rowHeight - box.clientHeight + 8;
  }, [scroller, rowHeight]);

  React.useEffect(() => {
    if (!pending.current) return;
    const el = list.current?.querySelector<HTMLElement>(`[data-path="${CSS.escape(pending.current)}"]`);
    if (!el) return;
    pending.current = null;
    el.focus({ preventScroll: true });
  });

  // The open file comes into view when another one is opened, and when its folder was read.
  const at = indexOf(selected);
  const shown = React.useRef<string | null>(null);
  React.useEffect(() => {
    if (!selected || at === -1 || shown.current === selected) return;
    shown.current = selected;
    reveal(at);
  }, [selected, at, reveal]);

  // The name of a new folder is typed where the folder will be, wherever the list was scrolled to.
  React.useEffect(() => { if (draftAt !== -1) reveal(draftAt); }, [draftAt, reveal]);

  const showAt = indexOf(show?.path);
  const seen = React.useRef<typeof show>(null);
  React.useEffect(() => {
    if (!show || showAt === -1 || seen.current === show) return;
    seen.current = show;
    reveal(showAt);
  }, [show, showAt, reveal]);

  const goTo = (index: number) => {
    const row = rows[index];
    if (row?.type !== "item") return;
    pending.current = row.path;
    setFocused(row.path);
    reveal(index);
  };
  const onKeyDown = (event: React.KeyboardEvent, index: number, item: TreeItem) => {
    if (event.target !== event.currentTarget || event.metaKey || event.ctrlKey || event.altKey) return;
    if (event.key === "Enter" || event.key === " ") {
      event.preventDefault();
      if (item.isDir) onToggle(item.path);
      else onOpen(item.path, event.key === "Enter" && event.shiftKey);
      return;
    }
    if (menu && (event.key === "ContextMenu" || (event.shiftKey && event.key === "F10"))) {
      event.preventDefault();
      openMenu(event.currentTarget);
      return;
    }
    const move = treeKeyMove(rows, index, event.key);
    if (!move) return;
    event.preventDefault();
    if (move.toggle) onToggle(move.toggle);
    if (move.focus !== undefined) goTo(move.focus);
  };
  /** The same menu as on a right click, below what was pressed. */
  const openMenu = (el: Element) => {
    const { left, bottom } = el.getBoundingClientRect();
    el.dispatchEvent(new MouseEvent("contextmenu", { bubbles: true, cancelable: true, button: 2, clientX: left + 4, clientY: bottom }));
  };

  const notePressed = (event: React.SyntheticEvent) => {
    const row = rows[indexOf((event.target as Element).closest<HTMLElement>("[data-path]")?.dataset.path)];
    pressed.current = row?.type === "item" ? row : null;
    if (!pressed.current || !menu) event.stopPropagation();
  };

  const body = (
    <div
      ref={list}
      role="tree"
      aria-label={label}
      data-slot="file-tree"
      className="relative"
      style={{ height: rows.length * rowHeight }}
      onContextMenuCapture={notePressed}
      onTouchStartCapture={notePressed}
      // The finger that opened the menu lifts: that is no tap on the row.
      onTouchEnd={(event) => { if (menuFor) event.preventDefault(); }}
    >
      {drawn.map((index) => {
        const row = rows[index]!;
        const style = { top: index * rowHeight, height: rowHeight };
        const inset = "absolute inset-x-0 flex min-w-0 items-center rounded-md px-2 text-[12.5px]";
        if (row.type === "note") {
          return (
            <div key={treeRowKey(row)} style={style} className={cn(inset, "text-muted-foreground-3")}>
              <Guides depth={row.depth} />
              {row.text ? <span className="truncate">{row.text}</span> : <><Skeleton className="size-3.5 rounded-[4px]" /><Skeleton className="ml-1.5 h-3 w-28 rounded-[4px]" /></>}
              {row.retry && <Button variant="ghost" size="xs" className="ml-1" onClick={row.retry}>Retry</Button>}
            </div>
          );
        }
        if (row.type === "draft") {
          return (
            <div key="draft" style={style} className={inset}>
              <Guides depth={row.depth} />
              <TreeItemIcon name="" isDir />
              <span className="flex min-w-0 flex-1 pl-1"><NameField initial="" label="Name of the new folder" onDone={(name) => onNamed?.(name, { parent: row.parent })} /></span>
            </div>
          );
        }
        const status = gitStatusMeta(row.status);
        const isSelected = selected === row.path;
        const zone = drop?.zone(row.isDir ? row.path : row.parent ?? "");
        return (
          <div
            key={treeRowKey(row)}
            role="treeitem"
            aria-label={row.name}
            aria-level={row.depth + 1}
            aria-expanded={row.isDir ? row.expanded : undefined}
            aria-selected={isSelected}
            data-path={row.path}
            data-slot="file-tree-row"
            tabIndex={index === stop ? 0 : -1}
            style={style}
            onFocus={() => setFocused(row.path)}
            onClick={() => (row.isDir ? onToggle(row.path) : onOpen(row.path, false))}
            onDoubleClick={() => !row.isDir && onOpen(row.path, true)}
            onKeyDown={(e) => onKeyDown(e, index, row)}
            {...zone}
            {...(coarse || renaming === row.path ? {} : drop?.row(row.path))}
            className={cn(
              inset,
              "group/row cursor-pointer text-foreground outline-none select-none transition-colors duration-100 hover:bg-row-hover focus-visible:ring-1 focus-visible:ring-ring focus-visible:ring-inset",
              (isSelected || menuFor === row) && "bg-secondary",
              drop?.target && drop.target === row.path && "bg-secondary-hover",
            )}
          >
            <Guides depth={row.depth} />
            <TreeItemIcon name={row.name} isDir={row.isDir} expanded={row.expanded} />
            {renaming === row.path ? (
              <span className="flex min-w-0 flex-1 pl-1"><NameField initial={row.name} label={`New name of ${row.name}`} onDone={(name) => onNamed?.(name, { path: row.path, parent: row.parent ?? "" })} /></span>
            ) : (
              <>
                <span className={cn("flex min-w-0 pl-1.5", row.detail && "shrink-0 max-w-[70%]", status?.textClass)}><FileName name={row.name} /></span>
                {row.detail && <span className="min-w-0 flex-1 truncate pl-2 text-[11.5px] text-muted-foreground-3">{row.detail}</span>}
                <span className={cn("ml-auto flex shrink-0 items-center pl-2 text-[11.5px] text-muted-foreground-3 tabular-nums transition-opacity duration-100", menu && "pointer-fine:group-hover/row:opacity-0")}>
                  {status ? <span title={status.label} className={cn("w-3 text-center", status.textClass)}>{status.letter}</span>
                    : row.changedInside && !row.expanded ? <span title="Changes inside" className="mx-[3px] size-1.5 rounded-full bg-warning-fg/70" />
                    : row.meta}
                </span>
                {menu && (
                  <Button
                    variant="ghost"
                    size="icon-xs"
                    tabIndex={-1}
                    aria-label={`Actions for ${row.name}`}
                    aria-haspopup="menu"
                    onClick={(e) => { e.stopPropagation(); openMenu(e.currentTarget); }}
                    onDoubleClick={(e) => e.stopPropagation()}
                    className="absolute right-1 size-5 text-muted-foreground-2 opacity-0 transition-opacity duration-100 hover:text-foreground group-hover/row:opacity-100 pointer-coarse:hidden"
                  >
                    <MoreHorizontal className="size-3.5" strokeWidth={1.75} />
                  </Button>
                )}
              </>
            )}
          </div>
        );
      })}
    </div>
  );
  if (!menu) return body;
  return (
    <ContextMenu onOpenChange={(open) => setMenuFor(open ? pressed.current : null)}>
      <ContextMenuTrigger render={body} />
      <ContextMenuContent
        data-slot="file-tree-menu"
        className="w-48"
        // Back to the row, unless a name is typed now.
        finalFocus={() => list.current?.querySelector("input") ? false : list.current?.querySelector<HTMLElement>(`[data-path="${CSS.escape(pressed.current?.path ?? "")}"]`) ?? false}
      >{menuFor && menu(menuFor)}</ContextMenuContent>
    </ContextMenu>
  );
}

const SKELETON = [["38%", 0], ["54%", 1], ["32%", 2], ["46%", 2], ["28%", 1], ["44%", 0], ["34%", 0]] as const;

export function FileTreeSkeleton({ depth = 0 }: { depth?: number }): React.JSX.Element {
  return (
    <div data-slot="file-tree-skeleton" aria-hidden="true">
      {SKELETON.map(([width, inner], i) => (
        <div key={i} className="flex h-7 items-center px-2 max-sm:h-[38px]">
          <Guides depth={depth + inner} />
          <Skeleton className="size-3.5 shrink-0 rounded-[4px]" />
          <Skeleton className="ml-1.5 h-3 rounded-[4px]" style={{ width }} />
        </div>
      ))}
    </div>
  );
}
