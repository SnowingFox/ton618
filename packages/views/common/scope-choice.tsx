/**
 * The quiet Personal | Workspace switch in the footer of Add a device and New project: two small
 * text radios with one tab stop, then who that is for.
 */
import * as React from "react";
import { Pressable, cn } from "@ton618/ui";

export type Scope = "personal" | "workspace";
const SCOPES: readonly Scope[] = ["personal", "workspace"];
const ARROWS = new Set(["ArrowLeft", "ArrowRight", "ArrowUp", "ArrowDown"]);

export function ScopeChoice({
  value,
  onChange,
  off = {},
  frozen = false,
  labels,
  slot,
  children,
}: React.PropsWithChildren<{
  value: Scope;
  onChange: (next: Scope) => void;
  /** Why a choice isn't there. */
  off?: Partial<Record<Scope, string>>;
  /** Shows the choice that was sent, while that is under way. */
  frozen?: boolean;
  /** Other words for a choice, when it has to say itself who gets access. */
  labels?: Partial<Record<Scope, string>>;
  slot: string;
}>): React.JSX.Element {
  const refs = React.useRef<Partial<Record<Scope, HTMLElement | null>>>({});
  const pick = (scope: Scope) => {
    if (scope !== value && !frozen && !off[scope]) onChange(scope);
  };
  return (
    <span className="flex min-w-0 items-center gap-2" data-slot={slot}>
      <span
        role="radiogroup"
        aria-label="Scope"
        className="inline-flex shrink-0 items-center gap-0.5"
        onKeyDown={(e) => {
          if (!ARROWS.has(e.key)) return;
          e.preventDefault();
          e.stopPropagation();
          const next: Scope = value === "workspace" ? "personal" : "workspace";
          if (frozen || off[next]) return;
          pick(next);
          refs.current[next]?.focus();
        }}
      >
        {SCOPES.map((scope) => {
          const checked = scope === value;
          const disabled = !checked && (frozen || Boolean(off[scope]));
          return (
            <Pressable
              key={scope}
              ref={(el: HTMLElement | null) => {
                refs.current[scope] = el;
              }}
              role="radio"
              aria-checked={checked}
              tabIndex={checked ? 0 : -1}
              disabled={disabled}
              title={disabled ? off[scope] : undefined}
              onClick={() => pick(scope)}
              className={cn(
                "h-6 rounded-md px-1.5 text-caption transition-colors duration-100 disabled:pointer-events-auto disabled:cursor-not-allowed disabled:opacity-40",
                checked ? "bg-row-hover text-foreground" : "text-muted-foreground-2 hover:text-foreground",
              )}
            >
              {labels?.[scope] ?? (scope === "personal" ? "Personal" : "Workspace")}
            </Pressable>
          );
        })}
      </span>
      {children}
    </span>
  );
}
