import * as React from "react";
import { Check, ChevronDown, FilePenLine, Hand, ShieldCheck, ShieldOff } from "lucide-react";
import type { PermissionMode } from "@ton618/core";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuTrigger,
  Sheet,
  SheetContent,
  SheetTitle,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  cn,
} from "@ton618/ui";
import { useIsMobile } from "./use-is-mobile";

interface PermissionModeOption {
  value: PermissionMode;
  label: string;
  shortLabel: string;
  description: string;
  icon: React.ComponentType<{ className?: string }>;
}

/** Order and copy follow the user's spec: Skip permissions (default), Auto, Accept edits, Ask. */
export const PERMISSION_MODE_OPTIONS: readonly PermissionModeOption[] = [
  {
    value: "bypassPermissions",
    label: "Skip permissions",
    shortLabel: "Skip",
    description: "Never ask — run commands and edits without prompting",
    icon: ShieldOff,
  },
  {
    value: "auto",
    label: "Auto",
    shortLabel: "Auto",
    description: "Auto-approve safe tool calls and edits",
    icon: ShieldCheck,
  },
  {
    value: "acceptEdits",
    label: "Accept edits",
    shortLabel: "Edits",
    description: "Auto-approve file edits; ask before running commands",
    icon: FilePenLine,
  },
  {
    value: "default",
    label: "Ask",
    shortLabel: "Ask",
    description: "Prompt before running shell commands or edits",
    icon: Hand,
  },
];

export function getPermissionModeLabel(mode: PermissionMode): string {
  switch (mode) {
    case "acceptEdits":
      return "Accept edits";
    case "auto":
      return "Auto";
    case "default":
      return "Ask";
    case "bypassPermissions":
    default:
      return "Skip permissions";
  }
}

export interface PermissionMenuProps {
  value: PermissionMode;
  onChange: (mode: PermissionMode) => void;
}

export function PermissionMenu({ value, onChange }: PermissionMenuProps): React.JSX.Element {
  const isMobile = useIsMobile();
  const [sheetOpen, setSheetOpen] = React.useState(false);

  const current =
    PERMISSION_MODE_OPTIONS.find((opt) => opt.value === value) ?? PERMISSION_MODE_OPTIONS[0]!;
  const Icon = current.icon;
  const label = getPermissionModeLabel(value);

  const triggerClass =
    "inline-flex h-7 shrink-0 cursor-pointer items-center gap-1.5 rounded-md px-2 text-caption font-medium text-muted-foreground-1 transition-colors outline-none hover:bg-secondary hover:text-foreground focus-visible:ring-1 focus-visible:ring-ring/40 data-[popup-open]:bg-secondary data-[popup-open]:text-foreground @max-[512px]/composer:w-7 @max-[512px]/composer:justify-center @max-[512px]/composer:gap-0 @max-[512px]/composer:px-0";

  const triggerInner = (
    <>
      <Icon className="size-3.5 shrink-0 text-muted-foreground-2" />
      <span className="whitespace-nowrap @max-[512px]/composer:hidden">{label}</span>
      <ChevronDown className="size-3 shrink-0 text-muted-foreground-3 @max-[512px]/composer:hidden" />
    </>
  );

  if (isMobile) {
    return (
      <>
        <button
          type="button"
          data-slot="permission-mode-trigger"
          aria-label={`Permissions: ${label}`}
          onClick={() => setSheetOpen(true)}
          className={cn(triggerClass, sheetOpen && "bg-secondary text-foreground")}
        >
          {triggerInner}
        </button>

        <Sheet open={sheetOpen} onOpenChange={setSheetOpen}>
          <SheetContent
            side="bottom"
            showCloseButton={false}
            data-slot="permission-mode-sheet"
            className="max-h-[80dvh] gap-0 overflow-y-auto rounded-t-2xl px-3 pt-2.5 pb-[calc(1rem+var(--safe-bottom))]"
          >
            <div className="mx-auto mb-2.5 h-1 w-9 rounded-full bg-border-3" aria-hidden="true" />
            <div className="px-2 pb-2">
              <SheetTitle className="text-label font-medium text-foreground">
                Permissions
              </SheetTitle>
            </div>
            <div className="flex flex-col gap-0.5">
              {PERMISSION_MODE_OPTIONS.map((opt) => {
                const selected = opt.value === value;
                const OptIcon = opt.icon;
                return (
                  <button
                    key={opt.value}
                    type="button"
                    onClick={() => {
                      onChange(opt.value);
                      setSheetOpen(false);
                    }}
                    className={cn(
                      "flex min-h-11 w-full cursor-pointer items-start gap-2.5 rounded-lg px-2.5 py-2 text-left text-label transition-colors active:bg-popover-hover",
                      selected ? "bg-popover-hover" : "hover:bg-popover-hover",
                    )}
                  >
                    <OptIcon className="mt-0.5 size-4 shrink-0 text-muted-foreground-2" />
                    <div className="flex min-w-0 flex-1 flex-col">
                      <span className="font-medium text-foreground">{opt.label}</span>
                      <span className="text-micro text-muted-foreground-2">
                        {opt.description}
                      </span>
                    </div>
                    {selected && <Check className="mt-0.5 size-4 shrink-0 text-foreground" />}
                  </button>
                );
              })}
            </div>
          </SheetContent>
        </Sheet>
      </>
    );
  }

  return (
    <DropdownMenu>
      <Tooltip>
        <TooltipTrigger
          render={
            <DropdownMenuTrigger
              render={
                <button
                  type="button"
                  data-slot="permission-mode-trigger"
                  aria-label={`Permissions: ${label}`}
                  className={triggerClass}
                />
              }
            />
          }
        >
          {triggerInner}
        </TooltipTrigger>
        <TooltipContent side="top">Permissions · {label}</TooltipContent>
      </Tooltip>

      <DropdownMenuContent side="top" align="start" className="w-64">
        <DropdownMenuLabel>Permissions</DropdownMenuLabel>
        {PERMISSION_MODE_OPTIONS.map((opt) => {
          const selected = opt.value === value;
          const OptIcon = opt.icon;
          return (
            <DropdownMenuItem
              key={opt.value}
              onClick={() => onChange(opt.value)}
              className="flex items-start gap-2.5 py-1.5"
            >
              <OptIcon className="mt-0.5 size-3.5 text-muted-foreground-2" />
              <div className="flex min-w-0 flex-1 flex-col">
                <span className="font-medium text-foreground">{opt.label}</span>
                <span className="text-micro text-muted-foreground-2">{opt.description}</span>
              </div>
              {selected && <Check className="mt-0.5 size-3.5 shrink-0 text-foreground" />}
            </DropdownMenuItem>
          );
        })}
      </DropdownMenuContent>
    </DropdownMenu>
  );
}
