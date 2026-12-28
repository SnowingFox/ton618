import * as React from "react";
import { ChevronRight, Info, Lock, Users } from "lucide-react";
import type { ProjectScope } from "@ton618/core";
import { Pressable, Tooltip, TooltipContent, TooltipTrigger, cn } from "@ton618/ui";
import { PaletteFooter, ROW, SectionLabel } from "./new-project-palette";

/** Tooltip for machine-only sources when Workspace is chosen in Step 1 (TON-593). */
export const PERSONAL_ONLY_FOLDER_TOOLTIP = "Personal only — folder projects run only on your own device";

/**
 * Quiet info icon + tooltip on a disabled option row. Works on hover, keyboard focus, and touch tap
 * without selecting the row beneath it.
 */
export function DisabledInfoIcon({ text, slot = "source-disabled-info" }: { text: string; slot?: string }): React.JSX.Element {
  const [open, setOpen] = React.useState(false);
  const touched = React.useRef(false);
  const wasOpen = React.useRef(false);
  return (
    <Tooltip
      open={open}
      onOpenChange={(next) => {
        if (!touched.current) setOpen(next);
        else if (!next) setOpen(false);
      }}
    >
      <TooltipTrigger
        closeOnClick={false}
        render={
          <span
            tabIndex={0}
            role="button"
            aria-label={text}
            data-slot={slot}
            onPointerDown={(event) => {
              touched.current = event.pointerType === "touch";
              wasOpen.current = open;
            }}
            onClick={(event) => {
              event.preventDefault();
              event.stopPropagation();
              if (touched.current) setOpen(!wasOpen.current);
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
}

/**
 * Step 1 of New project (TON-593): choose Personal or Workspace inside the main dialog box before
 * moving to the source list.
 */
export function ScopeStep({
  value,
  personalOff,
  onPick,
  onClose,
}: {
  value: ProjectScope;
  personalOff?: string;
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
    },
    {
      id: "workspace",
      label: "Workspace",
      description: "Everyone in the workspace can see and open it.",
      icon: <Users className="size-4 shrink-0 text-muted-foreground-1" />,
    },
  ];
  const initialIndex = (() => {
    const preferred = options.findIndex((o) => o.id === value && !o.disabledReason);
    if (preferred >= 0) return preferred;
    return Math.max(0, options.findIndex((o) => !o.disabledReason));
  })();
  const [active, setActive] = React.useState(initialIndex);
  const listRef = React.useRef<HTMLDivElement>(null);

  React.useEffect(() => {
    listRef.current?.focus();
  }, []);

  React.useEffect(() => {
    if (options[active]?.disabledReason) {
      const next = options.findIndex((o) => !o.disabledReason);
      if (next >= 0) setActive(next);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps -- only when personalOff disables the active row
  }, [personalOff]);

  const move = (delta: number) => {
    for (let step = 1; step <= options.length; step++) {
      const candidate = (active + delta * step + options.length) % options.length;
      if (!options[candidate]?.disabledReason) {
        setActive(candidate);
        return;
      }
    }
  };

  const pick = (opt: ScopeOption | undefined) => {
    if (!opt || opt.disabledReason) return;
    onPick(opt.id);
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
        {options.map((opt, i) => {
          const disabled = Boolean(opt.disabledReason);
          const selected = !disabled && active === i;
          if (disabled) {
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
