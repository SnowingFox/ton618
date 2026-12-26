import * as React from "react";
import { X } from "lucide-react";
import { Button, Pressable, Skeleton, cn } from "@ton618/ui";

export interface NewProjectTab {
  id: string;
  label: string;
  icon: React.ReactNode;
}

/** The top of New project: where the code is. With one place there is nothing to choose, so only its name stands there. */
export function NewProjectTabs({ tabs, value, loading, frozen, onChange, onClose }: {
  tabs: readonly NewProjectTab[];
  value: string;
  /** It isn't known yet which places there are. */
  loading: boolean;
  /** A project is being created. */
  frozen: boolean;
  onChange: (id: string) => void;
  onClose: () => void;
}): React.JSX.Element {
  const refs = React.useRef(new Map<string, HTMLElement | null>());
  const move = (e: React.KeyboardEvent, by: number) => {
    e.preventDefault();
    const at = tabs.findIndex((s) => s.id === value);
    const next = tabs[(at + by + tabs.length) % tabs.length];
    if (!next || frozen) return;
    onChange(next.id);
    refs.current.get(next.id)?.focus();
  };
  const look = "inline-flex h-7 items-center gap-1.5 rounded-md px-2 text-caption font-medium [&_svg]:size-3.5 max-sm:h-9";
  return (
    <div className="flex h-12 shrink-0 items-center gap-1 px-3 max-sm:h-auto max-sm:pt-[max(0.5rem,env(safe-area-inset-top))]" data-slot="new-project-tabs">
      {loading ? (
        <>
          <Skeleton className="h-7 w-20 rounded-md" />
          <Skeleton className="h-7 w-28 rounded-md" />
        </>
      ) : tabs.length < 2 ? (
        tabs.map((s) => <span key={s.id} className={cn(look, "text-foreground")}>{s.icon}{s.label}</span>)
      ) : (
        <div role="tablist" aria-label="Where the code is" className="flex items-center gap-1"
          onKeyDown={(e) => (e.key === "ArrowRight" ? move(e, 1) : e.key === "ArrowLeft" ? move(e, -1) : undefined)}>
          {tabs.map((s) => {
            const on = s.id === value;
            return (
              <Pressable key={s.id} ref={(el: HTMLElement | null) => void refs.current.set(s.id, el)} role="tab" aria-selected={on} tabIndex={on ? 0 : -1}
                disabled={frozen && !on} onClick={() => !on && onChange(s.id)}
                className={cn(look, "transition-colors duration-100", on ? "bg-secondary text-foreground" : "text-muted-foreground-2 hover:text-foreground")}>
                {s.icon}{s.label}
              </Pressable>
            );
          })}
        </div>
      )}
      <Button variant="ghost" size="icon-sm" className="ml-auto text-muted-foreground-2" aria-label="Close" onClick={onClose}><X /></Button>
    </div>
  );
}

/** The bottom of both tabs: who it is for, if there is a choice, and the one button. */
export function NewProjectFooter({ scope, children }: { scope?: React.ReactNode; children: React.ReactNode }): React.JSX.Element {
  return (
    <div className="flex h-12 shrink-0 items-center justify-between gap-3 border-t-[0.5px] border-border-1 px-3 max-sm:h-auto max-sm:py-3 max-sm:pb-[max(0.75rem,env(safe-area-inset-bottom))]">
      <span className="flex min-w-0 items-center">{scope}</span>
      {children}
    </div>
  );
}

/** As high in every state, so nothing moves when the list comes. */
export const TAB_BODY = "no-scrollbar flex h-[min(300px,45dvh)] flex-col overflow-y-auto px-1.5 pb-1.5 max-sm:h-auto max-sm:flex-1";

/** The one thing to do before there is a list. */
export function TabAction({ children }: { children: React.ReactNode }): React.JSX.Element {
  return <div className="flex h-[min(388px,60dvh)] items-center justify-center max-sm:h-auto max-sm:flex-1">{children}</div>;
}
