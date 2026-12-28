import * as React from "react";
import { ChevronRight, Info, Lock, Users } from "lucide-react";
import type { ProjectScope } from "@ton618/core";
import { Pressable, Skeleton, Tooltip, TooltipContent, TooltipTrigger, cn } from "@ton618/ui";
import { PaletteFooter, ROW, SectionLabel } from "./new-project-palette";

/** Tooltip for machine-only sources when Workspace is chosen in Step 1 (TON-593). */
export const PERSONAL_ONLY_FOLDER_TOOLTIP = "Personal only — folder projects run only on your own device";

/**
 * Quiet info button + tooltip on a disabled option row. Works on desktop hover, keyboard Tab/Enter,
 * and touch tap (staying open through reading until tapped again, blurred, Escape, or tap outside)
 * without selecting or triggering the row beside it.
 */
export function DisabledInfoIcon({ text, slot = "source-disabled-info" }: { text: string; slot?: string }): React.JSX.Element {
  const [open, setOpen] = React.useState(false);
  const touched = React.useRef(false);
  const wasOpen = React.useRef(false);
  const triggerRef = React.useRef<HTMLButtonElement>(null);

  React.useEffect(() => {
    if (!open || !touched.current) return;
    const onOutside = (event: PointerEvent) => {
      if (triggerRef.current && !triggerRef.current.contains(event.target as Node)) {
        touched.current = false;
        setOpen(false);
      }
    };
    const onKey = (event: KeyboardEvent) => {
      if (event.key === "Escape") {
        touched.current = false;
        setOpen(false);
      }
    };
    document.addEventListener("pointerdown", onOutside, true);
    document.addEventListener("keydown", onKey, true);
    return () => {
      document.removeEventListener("pointerdown", onOutside, true);
      document.removeEventListener("keydown", onKey, true);
    };
  }, [open]);

  return (
    <Tooltip
      open={open}
      onOpenChange={(next) => {
        // On touch, hover/pointer-leave fires right after tap and would flash the tooltip closed.
        if (touched.current) return;
        setOpen(next);
      }}
    >
      <TooltipTrigger
        closeOnClick={false}
        render={
          <Pressable
            ref={triggerRef}
            type="button"
            aria-label={text}
            aria-expanded={open}
            data-slot={slot}
            onPointerDown={(event) => {
              touched.current = event.pointerType === "touch";
              wasOpen.current = open;
              event.stopPropagation();
            }}
            onClick={(event) => {
              event.preventDefault();
              event.stopPropagation();
              if (touched.current) {
                const next = !wasOpen.current;
                if (!next) touched.current = false;
                setOpen(next);
              } else {
                setOpen((v) => !v);
              }
            }}
            onKeyDown={(event) => {
              if (event.key === "Enter" || event.key === " ") {
                event.preventDefault();
                event.stopPropagation();
                touched.current = false;
                setOpen((v) => !v);
              } else if (event.key === "Escape" && open) {
                event.preventDefault();
                event.stopPropagation();
                touched.current = false;
                setOpen(false);
              }
            }}
            onBlur={() => {
              touched.current = false;
              setOpen(false);
            }}
            className="relative inline-flex size-5 shrink-0 cursor-help items-center justify-center rounded-sm text-muted-foreground-2 outline-none transition-colors hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring/25 pointer-coarse:after:absolute pointer-coarse:after:-inset-2"
          />
        }
      >
        <Info aria-hidden="true" className="size-3.5" />
      </TooltipTrigger>
      <TooltipContent side="top">{text}</TooltipContent>
    </Tooltip>
  );
}

/** Quiet breadcrumb pill showing the scope picked in Step 1 on all following steps. */
export function ScopeBadge({ scope }: { scope: ProjectScope }): React.JSX.Element {
  const Icon = scope === "personal" ? Lock : Users;
  return (
    <span
      data-slot="new-project-scope-badge"
      className="inline-flex shrink-0 items-center gap-1 rounded-md bg-secondary px-2 py-0.5 text-micro font-medium text-muted-foreground-1"
    >
      <Icon aria-hidden="true" className="size-3 text-muted-foreground-2" />
      <span>{scope === "personal" ? "Personal" : "Workspace"}</span>
    </span>
  );
}

interface ScopeOption {
  id: ProjectScope;
  label: string;
  description: string;
  icon: React.ReactNode;
  disabledReason?: string;
  loading?: boolean;
}

/**
 * Step 1 of New project (TON-593): choose Personal or Workspace inside the main dialog box before
 * moving to the source list. Waits for the workspace policy before enabling Personal.
 */
export function ScopeStep({
  value,
  policyLoading,
  personalOff,
  workspaceOff,
  onPick,
  onClose,
}: {
  value: ProjectScope;
  policyLoading?: boolean;
  personalOff?: string;
  workspaceOff?: string;
  onPick: (scope: ProjectScope) => void;
  onClose: () => void;
}): React.JSX.Element {
  const options: ScopeOption[] = [
    {
      id: "personal",
      label: "Personal",
      description: "Only you can see and open it. Admins see its name.",
      icon: <Lock className="size-4 shrink-0 text-muted-foreground-1" />,
      disabledReason: personalOff,
      loading: policyLoading,
    },
    {
      id: "workspace",
      label: "Workspace",
      description: "Everyone in the workspace can see and open it.",
      icon: <Users className="size-4 shrink-0 text-muted-foreground-1" />,
      disabledReason: workspaceOff,
    },
  ];
  const isBlocked = (o: ScopeOption | undefined) => !o || Boolean(o.disabledReason) || Boolean(o.loading);
  const initialIndex = (() => {
    const preferred = options.findIndex((o) => o.id === value && !isBlocked(o));
    if (preferred >= 0) return preferred;
    return Math.max(0, options.findIndex((o) => !isBlocked(o)));
  })();
  const [active, setActive] = React.useState(initialIndex);
  const listRef = React.useRef<HTMLDivElement>(null);

  React.useEffect(() => {
    listRef.current?.focus();
  }, []);

  React.useEffect(() => {
    if (isBlocked(options[active])) {
      const next = options.findIndex((o) => !isBlocked(o));
      if (next >= 0) setActive(next);
    } else if (!policyLoading && value === "personal" && !personalOff && active !== 0) {
      setActive(0);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps -- keep cursor on an enabled option as policy resolves
  }, [policyLoading, personalOff, workspaceOff]);

  const move = (delta: number) => {
    for (let step = 1; step <= options.length; step++) {
      const candidate = (active + delta * step + options.length) % options.length;
      if (!isBlocked(options[candidate])) {
        setActive(candidate);
        return;
      }
    }
  };

  const pick = (opt: ScopeOption | undefined) => {
    if (isBlocked(opt)) return;
    onPick(opt!.id);
  };

  return (
    <>
      <div className="flex h-12 shrink-0 items-center justify-between border-b-[0.5px] border-border-1 px-4 max-sm:pt-[env(safe-area-inset-top)]">
        <span className="text-label font-medium text-foreground">New project</span>
      </div>
      <div
        ref={listRef}
        role="listbox"
        tabIndex={0}
        aria-label="Who is this project for?"
        onKeyDown={(e) => {
          // Ignore keystrokes from child controls (such as an info button).
          if (e.target !== e.currentTarget || policyLoading) return;
          if (e.key === "ArrowDown") {
            e.preventDefault();
            move(1);
          } else if (e.key === "ArrowUp") {
            e.preventDefault();
            move(-1);
          } else if (e.key === "Enter" && !e.nativeEvent.isComposing) {
            e.preventDefault();
            pick(options[active]);
          }
        }}
        className="flex flex-col gap-0.5 p-1.5 outline-none"
      >
        <SectionLabel>Who is this project for?</SectionLabel>
        {policyLoading ? (
          <div aria-hidden="true" data-slot="scope-loading" className="flex flex-col gap-0.5">
            {[0, 1].map((i) => (
              <div key={i} className={cn(ROW, "min-h-14 cursor-default py-2.5")}>
                <Skeleton className="size-4 shrink-0 rounded-sm" />
                <span className="flex min-w-0 flex-1 flex-col gap-1.5">
                  <Skeleton className="h-3.5 w-24" />
                  <Skeleton className="h-3 w-56" />
                </span>
              </div>
            ))}
          </div>
        ) : options.map((opt, i) => {
          const blocked = isBlocked(opt);
          const selected = !blocked && active === i;
          if (blocked) {
            return (
              <div
                key={opt.id}
                data-slot={`scope-option-${opt.id}`}
                className={cn(ROW, "min-h-14 cursor-not-allowed py-2.5")}
              >
                <div
                  role="option"
                  aria-selected={false}
                  aria-disabled="true"
                  data-index={i}
                  onClick={() => pick(opt)}
                  className="flex min-w-0 flex-1 items-center gap-3 opacity-55"
                >
                  {opt.icon}
                  <span className="flex min-w-0 flex-1 flex-col gap-0.5">
                    <span className="truncate font-medium text-foreground">{opt.label}</span>
                    <span className="text-caption text-muted-foreground-2">{opt.description}</span>
                  </span>
                </div>
                <DisabledInfoIcon text={opt.disabledReason!} slot="scope-disabled-info" />
              </div>
            );
          }
          return (
            <div
              key={opt.id}
              role="option"
              aria-selected={selected}
              data-slot={`scope-option-${opt.id}`}
              data-index={i}
              onMouseMove={() => active !== i && setActive(i)}
              onClick={() => pick(opt)}
              className={cn(
                ROW,
                "min-h-14 py-2.5",
                selected && "bg-popover-hover",
              )}
            >
              {opt.icon}
              <span className="flex min-w-0 flex-1 flex-col gap-0.5">
                <span className="truncate font-medium text-foreground">{opt.label}</span>
                <span className="text-caption text-muted-foreground-2">{opt.description}</span>
              </span>
              <ChevronRight aria-hidden="true" className="size-3.5 shrink-0 text-muted-foreground-3" />
            </div>
          );
        })}
      </div>
      <PaletteFooter
        hints={[
          { keys: "↵", label: "Continue" },
          { keys: "Esc", label: "Close" },
        ]}
        action={
          <Pressable
            type="button"
            onClick={onClose}
            className="hidden h-10 flex-1 rounded-md border border-border-2 text-caption max-sm:inline-flex max-sm:items-center max-sm:justify-center"
          >
            Close
          </Pressable>
        }
      />
    </>
  );
}
