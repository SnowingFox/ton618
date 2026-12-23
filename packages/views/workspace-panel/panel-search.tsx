import * as React from "react";
import { GitPullRequest, MessageCircle, PanelsTopLeft, Search, X } from "lucide-react";
import { usePlatform, useThreads, type PullRequestInfo } from "@ton618/core";
import { Button, Input, Pressable, Skeleton, cn } from "@ton618/ui";
import { useOpenThread } from "../entities/open-thread-beside";
import { useDebouncedValue, useListCursor } from "../projects/combobox";
import { SIDEBAR_ALL_THREADS_PARAMS } from "../shell/sidebar-params";
import { panelSearchItems, type PanelSearchItem, type SearchScope } from "./panel-search-model";

export function PanelSearch({ threadId, autoFocus, views, prs, scope, onScope, children }: {
  threadId: string;
  autoFocus: boolean;
  views: readonly PanelSearchItem[];
  prs: readonly PullRequestInfo[];
  scope: SearchScope;
  onScope: (scope: SearchScope) => void;
  children: React.ReactNode;
}) {
  const input = React.useRef<HTMLInputElement>(null);
  const listId = React.useId();
  const [value, setValue] = React.useState("");
  const query = value.trim();
  const searching = Boolean(query) || scope !== "all";
  const debounced = useDebouncedValue(query);
  const openThread = useOpenThread();
  const platform = usePlatform();
  const wantThreads = searching && scope !== "views";
  const recent = useThreads(SIDEBAR_ALL_THREADS_PARAMS, { enabled: wantThreads, staleTime: 30_000 });
  const remote = useThreads({ q: debounced, archived: false, limit: 60 }, {
    enabled: wantThreads && Boolean(debounced) && query === debounced,
    staleTime: 30_000,
  });
  const threads = new Map((recent.data ?? []).map((t) => [t.id, t]));
  if (query === debounced) for (const thread of remote.data ?? []) threads.set(thread.id, thread);
  const items = searching ? panelSearchItems({
    query, scope, views, prs, threadId, threads: [...threads.values()], openThread,
    openUrl: (url) => void platform.openExternal(url),
  }) : [];
  const loading = wantThreads && (recent.isLoading || query !== debounced || remote.isLoading);
  const cursor = useListCursor(items.length, `${scope}:${query}`);
  const active = items[cursor.active];
  const optionId = (i: number) => `${listId}-${i}`;

  React.useEffect(() => {
    if (scope !== "all" || autoFocus) input.current?.focus();
  }, [scope, autoFocus]);
  React.useEffect(() => {
    const focus = (event: KeyboardEvent) => {
      if (event.key !== "/" || event.ctrlKey || event.altKey || event.metaKey || event.defaultPrevented || event.isComposing) return;
      const target = event.target;
      if (target instanceof HTMLElement && (target.isContentEditable || target.closest("input, textarea, select, [role=textbox], [role=menu]"))) return;
      if (!input.current?.getClientRects().length || input.current.closest("[inert]")) return;
      if (target instanceof Element && target.closest('[role="dialog"]') && !target.closest('[role="dialog"]')?.contains(input.current)) return;
      event.preventDefault();
      input.current.focus();
      input.current.select();
    };
    document.addEventListener("keydown", focus);
    return () => document.removeEventListener("keydown", focus);
  }, []);

  function choose(item: PanelSearchItem) {
    onScope("all");
    setValue("");
    item.open();
  }

  function clear() {
    onScope("all");
    setValue("");
    input.current?.focus();
  }

  const placeholder = scope === "threads" ? "Search threads" : scope === "views" ? "Search all views" : "Search threads, pull requests and tabs";
  return (
    <>
      <div className="relative flex h-10 items-center text-muted-foreground-2">
        <Search aria-hidden className="pointer-events-none absolute left-2 size-4" />
        <Input
          ref={input}
          role="combobox"
          aria-label={placeholder}
          aria-expanded={searching}
          aria-controls={searching ? listId : undefined}
          aria-activedescendant={active ? optionId(cursor.active) : undefined}
          aria-autocomplete="list"
          autoComplete="off"
          placeholder={placeholder}
          value={value}
          onChange={(event) => setValue(event.target.value)}
          className="h-10 rounded-lg pr-8 pl-8 text-label max-sm:text-base"
          onKeyDown={(event) => {
            if (event.nativeEvent.isComposing) return;
            if (event.key === "Escape" && searching) {
              event.preventDefault();
              event.stopPropagation();
              clear();
            } else if (event.key === "Enter" && active) {
              event.preventDefault();
              choose(active);
            } else if (items.length && (event.key === "ArrowUp" || event.key === "ArrowDown")) {
              event.preventDefault();
              const delta = event.key === "ArrowUp" ? -1 : 1;
              cursor.move(delta);
              document.getElementById(optionId((cursor.active + delta + items.length) % items.length))?.scrollIntoView({ block: "nearest" });
            }
          }}
        />
        {searching ? (
          <Button variant="ghost" size="icon-sm" aria-label="Clear search" onClick={clear} className="absolute right-1"><X /></Button>
        ) : <kbd className="pointer-events-none absolute right-2 grid size-4 place-items-center rounded bg-secondary text-caption">/</kbd>}
      </div>
      <div className={searching ? "hidden" : "contents"}>{children}</div>
      {searching && (
        <div role="listbox" aria-label={placeholder} id={listId} aria-busy={loading}>
          {items.map((item, i) => {
            const Icon = item.key.startsWith("thread:") ? MessageCircle : item.key.startsWith("pr:") ? GitPullRequest : PanelsTopLeft;
            return (
              <Pressable
                key={item.key}
                id={optionId(i)}
                role="option"
                tabIndex={-1}
                aria-selected={active === item}
                className={cn("flex h-8 w-full items-center gap-2 rounded-md px-2 text-left text-label", active === item && "bg-secondary")}
                onPointerMove={() => cursor.setActive(i)}
                onClick={() => choose(item)}
              >
                <Icon aria-hidden className="size-4 shrink-0 text-muted-foreground-2" />
                <span className="min-w-0 flex-1 truncate">{item.label}</span>
                <span className="max-w-1/3 truncate text-caption text-muted-foreground-2">{item.detail}</span>
              </Pressable>
            );
          })}
          {loading && <Skeleton className="m-2 h-4 w-2/3" />}
          {!loading && !items.length && <p role="status" className="p-2 text-caption text-muted-foreground-2">
            {wantThreads && (query ? remote.error : recent.error) ? "Couldn’t search threads." : "No results"}
          </p>}
        </div>
      )}
    </>
  );
}
