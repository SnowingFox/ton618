import * as React from "react";
import {
  Brain,
  Check,
  ChevronRight,
  Eraser,
  ListTodo,
  MessageCircleQuestion,
  Minimize2,
  Plus,
  Sparkles,
  SquareTerminal,
  Target,
  Zap,
} from "lucide-react";
import type { EffortLevel, ModelCatalogEntry, SkillEntry } from "@ton618/core";
import { Button, ProviderLogo, cn } from "@ton618/ui";
import { resolveModelBrandLogo } from "../common/format";
import type { SlashCommandId, SlashCommandItem } from "./composer-logic";

const COMMAND_ICONS: Record<SlashCommandId, React.ComponentType<{ className?: string; strokeWidth?: number }>> = {
  plan: ListTodo,
  model: Sparkles,
  reasoning: Brain,
  new: Plus,
  side: MessageCircleQuestion,
  compact: Minimize2,
  fast: Zap,
  clear: Eraser,
  outcomes: Target,
};

export const EFFORT_OPTIONS: readonly { id: EffortLevel; label: string }[] = [
  { id: "low", label: "Low" },
  { id: "medium", label: "Medium" },
  { id: "high", label: "High" },
  { id: "xhigh", label: "XHigh" },
  { id: "max", label: "Max" },
];

/** One row of the slash menu: a command, a skill, or a submenu option (model / effort). */
export type SlashRow =
  | { kind: "command"; command: SlashCommandItem }
  | { kind: "skill"; skill: SkillEntry }
  | { kind: "model"; model: ModelCatalogEntry; active: boolean }
  | { kind: "effort"; effort: EffortLevel; label: string; active: boolean };

const ROW =
  "flex w-full cursor-pointer items-center gap-2 rounded-md px-2 h-8 text-left text-[13px] outline-none transition-colors";

/** Compact slash menu: icon, label, and the command (or a chevron for submenus) on the right. */
export function SlashMenu({
  rows,
  highlighted,
  submenuTitle,
  menuRef,
  onHighlight,
  onSelect,
  onBack,
}: {
  rows: readonly SlashRow[];
  highlighted: number;
  /** Shown as a back header while a submenu (Model, Reasoning) is open. */
  submenuTitle?: string;
  menuRef?: React.Ref<HTMLDivElement>;
  onHighlight: (index: number) => void;
  onSelect: (row: SlashRow) => void;
  onBack: () => void;
}): React.JSX.Element {
  const firstSkill = rows.findIndex((r) => r.kind === "skill");
  return (
    <div
      ref={menuRef}
      data-slot="composer-slash-menu"
      className="absolute right-0 bottom-full left-0 z-30 mb-2 flex max-h-[min(420px,55vh)] flex-col overflow-hidden rounded-[var(--radius-overlay)] border-[0.5px] border-[var(--card-hairline)] bg-popover shadow-[var(--sh-overlay)] sm:right-auto sm:w-[340px]"
    >
      {submenuTitle && (
        <Button
          type="button"
          onMouseDown={(e) => {
            e.preventDefault();
            onBack();
          }}
          variant="ghost" className="flex h-8 shrink-0 cursor-pointer items-center gap-1.5 border-b-[0.5px] border-border-1 px-3 text-left text-micro font-medium text-muted-foreground-2 transition-colors hover:text-foreground"
        >
          <ChevronRight className="size-3 rotate-180" />
          <span>{submenuTitle}</span>
        </Button>
      )}
      <div role="listbox" className="no-scrollbar min-h-0 flex-1 overflow-y-auto p-1">
        {rows.map((row, idx) => {
          const active = idx === highlighted;
          const props = {
            type: "button" as const,
            role: "option",
            "aria-selected": active,
            "data-slash-idx": idx,
            onMouseEnter: () => onHighlight(idx),
            onMouseDown: (e: React.MouseEvent) => {
              e.preventDefault();
              onSelect(row);
            },
            variant: "ghost" as const,
            className: cn(ROW, active ? "bg-popover-hover text-foreground" : "text-foreground/90"),
          };
          if (row.kind === "command") {
            const Icon = COMMAND_ICONS[row.command.id] ?? SquareTerminal;
            return (
              <Button key={`cmd:${row.command.id}`} {...props} title={row.command.description}>
                <Icon strokeWidth={1.6} className="size-4 shrink-0 text-muted-foreground-1" />
                <span className="min-w-0 flex-1 truncate">{row.command.label}</span>
                <span className="shrink-0 font-mono text-[12px] text-muted-foreground-3">{row.command.command}</span>
                {row.command.submenu && <ChevronRight className="size-3.5 shrink-0 text-muted-foreground-3" />}
              </Button>
            );
          }
          if (row.kind === "skill") {
            return (
              <React.Fragment key={`skill:${row.skill.scope}:${row.skill.name}`}>
                {idx === firstSkill && (
                  <div className="px-2 pt-1.5 pb-0.5 text-[11px] font-medium text-muted-foreground-3">Skills</div>
                )}
                <Button {...props} title={row.skill.description}>
                  <Sparkles strokeWidth={1.6} className="size-4 shrink-0 text-token-skill" />
                  <span className="min-w-0 flex-1 truncate">{row.skill.name}</span>
                  <span className="max-w-[45%] shrink truncate text-[12px] text-muted-foreground-3">{row.skill.description}</span>
                </Button>
              </React.Fragment>
            );
          }
          if (row.kind === "model") {
            return (
              <Button key={`model:${row.model.key}:${row.model.routeId}`} {...props}>
                <ProviderLogo provider={resolveModelBrandLogo(row.model)} size={14} className="shrink-0" />
                <span className="min-w-0 flex-1 truncate">{row.model.name}</span>
                <span className="shrink-0 text-[12px] text-muted-foreground-3">{row.model.routeLabel}</span>
                {row.active && <Check className="size-3.5 shrink-0 text-foreground" />}
              </Button>
            );
          }
          return (
            <Button key={`effort:${row.effort}`} {...props}>
              <Brain strokeWidth={1.6} className="size-4 shrink-0 text-muted-foreground-1" />
              <span className="min-w-0 flex-1 truncate">{row.label}</span>
              {row.active && <Check className="size-3.5 shrink-0 text-foreground" />}
            </Button>
          );
        })}
      </div>
    </div>
  );
}
