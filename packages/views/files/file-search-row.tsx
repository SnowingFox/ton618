import * as React from "react";
import { Search, X } from "lucide-react";
import { registerClientStateResetListener } from "@ton618/core";
import { Button, Input, Kbd } from "@ton618/ui";

/** The one line above a tree: what is searched, and quiet icons at its end. */
export function FileSearchRow({ value, onChange, placeholder, inputRef, shortcut, children }: {
  value: string;
  onChange: (value: string) => void;
  placeholder: string;
  inputRef: React.RefObject<HTMLInputElement | null>;
  shortcut?: string;
  children?: React.ReactNode;
}): React.JSX.Element {
  return (
    <div data-slot="file-search-row" className="flex h-9 shrink-0 items-center gap-1 border-b-[0.5px] border-border-1 pr-2 pl-4 max-sm:h-11">
      <Search strokeWidth={1.6} aria-hidden="true" className="size-3.5 shrink-0 text-muted-foreground-2" />
      <Input
        ref={inputRef}
        type="text"
        value={value}
        spellCheck={false}
        autoComplete="off"
        onChange={(e) => onChange(e.target.value)}
        onKeyDown={(e) => {
          if (e.key !== "Escape" || !value || e.nativeEvent.isComposing) return;
          e.stopPropagation();
          onChange("");
        }}
        aria-label={placeholder}
        placeholder={placeholder}
        className="h-7 min-w-0 flex-1 rounded-none border-0 bg-transparent px-1 text-[12.5px] font-normal text-foreground shadow-none placeholder:text-muted-foreground-2 max-sm:text-base"
      />
      {value ? (
        <Button variant="ghost" size="icon-xs" aria-label="Clear search" className="text-muted-foreground-2 hover:text-foreground" onClick={() => { onChange(""); inputRef.current?.focus(); }}>
          <X strokeWidth={1.75} />
        </Button>
      ) : shortcut && <Kbd className="border-0 text-[11px] font-normal text-muted-foreground-2 pointer-coarse:hidden">{shortcut}</Kbd>}
      {children}
    </div>
  );
}

/** What is typed, a moment later: a listing on another computer isn't read for every key. */
export function useSettledQuery(value: string): string {
  const [settled, setSettled] = React.useState(value.trim());
  React.useEffect(() => {
    const clean = value.trim();
    if (!clean) return setSettled("");
    const timer = window.setTimeout(() => setSettled(clean), 140);
    return () => window.clearTimeout(timer);
  }, [value]);
  return value.trim() ? settled : "";
}

/** Threads whose Files should take the caret (⌘P); the tab may not be drawn yet when it is asked for. */
const wanted = new Set<string>();
const listeners = new Set<() => void>();
registerClientStateResetListener(() => wanted.clear());

export function askForFileSearch(threadId: string): void {
  wanted.add(threadId);
  for (const listener of listeners) listener();
}

export function useFileSearchFocus(threadId: string, input: React.RefObject<HTMLInputElement | null>): void {
  React.useEffect(() => {
    const take = () => {
      if (!wanted.delete(threadId)) return;
      input.current?.focus();
      input.current?.select();
    };
    take();
    listeners.add(take);
    return () => void listeners.delete(take);
  }, [threadId, input]);
}
