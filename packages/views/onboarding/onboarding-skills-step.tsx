import * as React from "react";
import { Check, Plug, RefreshCw, Sparkles } from "lucide-react";
import type { LocalDiscoveryResult } from "@ton618/core";
import {
  Button,
  DotGridLoader,
  IconTile,
  Pill,
  Pressable,
  SegmentedControl,
  SegmentedControlItem,
  Skeleton,
  cn,
} from "@ton618/ui";
import { StepHeader } from "./bare-route-chrome";
import {
  ONBOARDING_GROUP_CLASS,
  sourceDisplayName,
  type GroupedImportSource,
} from "./onboarding-model";

export interface OnboardingSkillsStepProps {
  discovering: boolean;
  discovery: LocalDiscoveryResult | null;
  groupedImportSources: GroupedImportSource[];
  canShareImport: boolean;
  importScope: "workspace" | "personal";
  onImportScopeChange: (scope: "workspace" | "personal") => void;
  selectedSkills: Record<string, boolean>;
  onToggleSkill: (key: string, checked: boolean) => void;
  selectedMcps: Record<string, boolean>;
  onToggleMcp: (key: string, checked: boolean) => void;
  importDone: { skills: number; mcps: number } | null;
  onRescan: () => void;
}

export function OnboardingSkillsStep({
  discovering,
  discovery,
  groupedImportSources,
  canShareImport,
  importScope,
  onImportScopeChange,
  selectedSkills,
  onToggleSkill,
  selectedMcps,
  onToggleMcp,
  importDone,
  onRescan,
}: OnboardingSkillsStepProps): React.JSX.Element {
  return (
    <div className="flex flex-col gap-5">
      <StepHeader
        title="Import your local Skills & MCP"
        description={
          <>
            Bring skills and MCP servers from{" "}
            <code className="font-mono text-foreground">~/.claude</code>,{" "}
            <code className="font-mono text-foreground">~/.codex</code>, and{" "}
            <code className="font-mono text-foreground">~/.agents</code>.
          </>
        }
        action={
          !discovery?.desktopRequired ? (
            <Button
              type="button"
              variant="ghost"
              size="xs"
              disabled={discovering}
              onClick={onRescan}
              className="text-muted-foreground-1"
            >
              <RefreshCw className="size-3.5" />
              <span>Rescan</span>
            </Button>
          ) : undefined
        }
      />

      {discovering ? (
        <div className={cn(ONBOARDING_GROUP_CLASS, "divide-y-0")}>
          <div className="flex items-center gap-2 bg-section px-4 py-2.5 text-caption text-muted-foreground-1">
            <DotGridLoader size={12} label="Scanning local directories" />
            <span className="ton-shimmer">
              Scanning ~/.claude, ~/.codex, and ~/.agents…
            </span>
          </div>
          <div className="flex flex-col gap-2 p-4" aria-hidden="true">
            <Skeleton className="h-10 w-full rounded-md" />
            <Skeleton className="h-10 w-full rounded-md" />
            <Skeleton className="h-10 w-full rounded-md" />
          </div>
        </div>
      ) : discovery?.desktopRequired ? (
        <div className="flex flex-col gap-3 rounded-[var(--radius-card)] bg-section p-4">
          <div className="flex items-center justify-between gap-3">
            <div className="flex min-w-0 items-center gap-3">
              <IconTile className="bg-card shadow-plate ring-[0.5px] ring-border-2">
                <Sparkles />
              </IconTile>
              <span className="text-label font-medium text-foreground">
                Optional: import local skills from the desktop app
              </span>
            </div>
          </div>
          <p className="text-caption leading-relaxed text-muted-foreground-2">
            Import your <code className="font-mono text-foreground">~/.claude</code>,{" "}
            <code className="font-mono text-foreground">~/.codex</code>, and{" "}
            <code className="font-mono text-foreground">~/.agents</code> skills and MCP
            servers anytime from TON 618 Desktop or{" "}
            <span className="font-medium text-foreground">
              Settings → Instructions &amp; MCP
            </span>
            .
          </p>
        </div>
      ) : groupedImportSources.length === 0 ? (
        <div className="flex flex-col items-center gap-2 rounded-[var(--radius-card)] bg-section px-4 py-8 text-center">
          <Sparkles className="size-5 text-muted-foreground-3" />
          <p className="text-label font-medium text-foreground">
            No local skills or MCP servers found
          </p>
          <p className="max-w-sm text-caption text-muted-foreground-2">
            Nothing was detected in ~/.claude, ~/.codex, or ~/.agents. You can add or
            import them anytime in Settings → Instructions &amp; MCP.
          </p>
        </div>
      ) : (
        <div className="flex flex-col gap-3">
          {/* Scope selector */}
          <div className="flex flex-wrap items-center justify-between gap-2">
            <span className="text-caption text-muted-foreground-1">Import scope</span>
            <SegmentedControl aria-label="Import scope">
              {(
                [
                  { id: "workspace" as const, label: "Share with workspace" },
                  { id: "personal" as const, label: "Personal only" },
                ] as const
              ).map((opt) => (
                <SegmentedControlItem
                  key={opt.id}
                  active={importScope === opt.id}
                  disabled={opt.id === "workspace" && !canShareImport}
                  onClick={() => onImportScopeChange(opt.id)}
                >
                  {opt.label}
                </SegmentedControlItem>
              ))}
            </SegmentedControl>
          </div>

          {/* Selectable grouped checklist */}
          <div className={cn(ONBOARDING_GROUP_CLASS, "max-h-[280px] overflow-y-auto")}>
            {groupedImportSources.map((group) => (
              <div key={group.source} className="flex flex-col">
                <div className="sticky top-0 z-[1] bg-card">
                  <div className="flex items-center justify-between bg-section px-4 py-1.5 text-micro font-medium text-muted-foreground-2">
                    <span>{sourceDisplayName(group.source)}</span>
                    <span className="tabular-nums">
                      {group.skills.length + group.mcps.length}
                    </span>
                  </div>
                </div>
                <div className="divide-y-[0.5px] divide-border-1">
                  {group.skills.map((sk) => {
                    const key = `${sk.source}:${sk.name}`;
                    const checked = Boolean(selectedSkills[key]);
                    return (
                      <Pressable
                        key={`sk-${key}`}
                        type="button"
                        role="checkbox"
                        aria-checked={checked}
                        onClick={() => onToggleSkill(key, !checked)}
                        className="flex w-full cursor-pointer items-start gap-3 px-4 py-2.5 text-left transition-colors hover:bg-secondary/35 focus-visible:bg-secondary/35 focus-visible:ring-0"
                      >
                        <span
                          aria-hidden="true"
                          className={cn(
                            "mt-0.5 flex size-3.5 shrink-0 items-center justify-center rounded-[3px] transition-colors",
                            checked
                              ? "bg-foreground text-background"
                              : "border border-border-3 bg-card",
                          )}
                        >
                          {checked && <Check className="size-2.5" strokeWidth={3} />}
                        </span>
                        <div className="flex min-w-0 flex-1 flex-col gap-0.5">
                          <div className="flex min-w-0 items-center gap-2">
                            <span className="truncate text-caption font-medium text-foreground">
                              {sk.name}
                            </span>
                            <Pill tone="outline" size="sm" className="font-mono">
                              SKILL
                            </Pill>
                          </div>
                          {sk.description && (
                            <span className="line-clamp-1 text-micro text-muted-foreground-2">
                              {sk.description}
                            </span>
                          )}
                        </div>
                      </Pressable>
                    );
                  })}
                  {group.mcps.map((srv) => {
                    const key = `${srv.source}:${srv.name}`;
                    const checked = Boolean(selectedMcps[key]);
                    return (
                      <Pressable
                        key={`mcp-${key}`}
                        type="button"
                        role="checkbox"
                        aria-checked={checked}
                        onClick={() => onToggleMcp(key, !checked)}
                        className="flex w-full cursor-pointer items-start gap-3 px-4 py-2.5 text-left transition-colors hover:bg-secondary/35 focus-visible:bg-secondary/35 focus-visible:ring-0"
                      >
                        <span
                          aria-hidden="true"
                          className={cn(
                            "mt-0.5 flex size-3.5 shrink-0 items-center justify-center rounded-[3px] transition-colors",
                            checked
                              ? "bg-foreground text-background"
                              : "border border-border-3 bg-card",
                          )}
                        >
                          {checked && <Check className="size-2.5" strokeWidth={3} />}
                        </span>
                        <div className="flex min-w-0 flex-1 flex-col gap-0.5">
                          <div className="flex min-w-0 items-center gap-2">
                            <Plug className="size-3 shrink-0 text-muted-foreground-2" />
                            <span className="truncate text-caption font-medium text-foreground">
                              {srv.name}
                            </span>
                            <Pill tone="neutral" size="sm" className="font-mono">
                              MCP · {srv.transport || "stdio"}
                            </Pill>
                          </div>
                          <span className="truncate font-mono text-micro text-muted-foreground-2">
                            {srv.url ||
                              `${srv.command ?? ""} ${(srv.args ?? []).join(" ")}`.trim()}
                          </span>
                        </div>
                      </Pressable>
                    );
                  })}
                </div>
              </div>
            ))}
          </div>

          <p className="text-micro text-muted-foreground-2">
            Imported skills and MCP servers sync to every Cloud sandbox.
          </p>

          {importDone && (
            <div className="flex items-center gap-2 rounded-[var(--radius-card)] bg-section px-3 py-2 text-caption text-foreground">
              <Check className="size-3.5 shrink-0 text-muted-foreground-1" />
              <span>
                Imported {importDone.skills} skills and {importDone.mcps} MCP servers.
              </span>
            </div>
          )}
        </div>
      )}
    </div>
  );
}
