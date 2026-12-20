import * as React from "react";
import { Cloud, FolderGit2, Laptop, Server } from "lucide-react";
import type {
  BackgroundTask,
  ExecutionTarget,
  HarnessId,
  Issue,
  Thread,
} from "@ton618/core";
import {
  DotGridLoader,
  ModelLogo,
  Pressable,
  Skeleton,
  cn,
  formatDuration,
} from "@ton618/ui";
import { FleetStatusGlyph } from "../captains/fleet-shared";
import { getThreadStatusMeta } from "../common/format";
import { formatModelDisplayName } from "../thread/thread-metrics";
import { isTaskActive } from "../thread/transcript-model";
import { inferModelBrand } from "./entity-chip-styles";
import {
  IssueStatusGlyph,
  resolveEffectiveIssueStatus,
} from "./issue-status-glyph";
import type { SubagentSummaryRow } from "./thread-preview-model";

function resolveRuntimeIcon(
  target?: ExecutionTarget,
  fallbackName?: string,
): React.ComponentType<{ className?: string }> | null {
  if (target) {
    if (target.machineId) return Cloud;
    if (target.kind === "local") return Laptop;
    return Server;
  }
  if (!fallbackName) return null;
  if (/cloud/i.test(fallbackName)) return Cloud;
  if (/local/i.test(fallbackName)) return Laptop;
  return Server;
}

function TargetRuntimeBadge({
  target,
  fallbackName,
}: {
  target?: ExecutionTarget;
  fallbackName?: string;
}): React.JSX.Element | null {
  if (target) {
    const Icon = target.machineId
      ? Cloud
      : target.kind === "local"
        ? Laptop
        : Server;
    const defaultLabel = target.machineId
      ? "Cloud"
      : target.kind === "local"
        ? "Local"
        : target.kind;
    const label = target.name || defaultLabel;
    return (
      <span className="inline-flex min-w-0 items-center gap-1 truncate">
        <Icon className="size-3 shrink-0 text-muted-foreground-2" />
        <span className="truncate">{label}</span>
      </span>
    );
  }
  if (!fallbackName) return null;
  const Icon = /cloud/i.test(fallbackName)
    ? Cloud
    : /local/i.test(fallbackName)
      ? Laptop
      : Server;
  return (
    <span className="inline-flex min-w-0 items-center gap-1 truncate">
      <Icon className="size-3 shrink-0 text-muted-foreground-2" />
      <span className="truncate">{fallbackName}</span>
    </span>
  );
}

export interface ThreadHoverCardBodyProps {
  code: string;
  title: string;
  href: string;
  status: Thread["status"];
  isCaptain: boolean;
  projectName?: string;
  target?: ExecutionTarget;
  fallbackTargetName?: string;
  rawModelKey?: string;
  harness?: HarnessId;
  issues?: readonly Issue[];
  subagents: readonly SubagentSummaryRow[];
  subagentsLoading: boolean;
  onNavigate: (e: React.MouseEvent) => void;
  onSelectIssue?: (issue: Issue) => void;
}

export function ThreadHoverCardBody({
  code,
  title,
  href,
  status,
  isCaptain,
  projectName,
  target,
  fallbackTargetName,
  rawModelKey,
  harness,
  issues,
  subagents,
  subagentsLoading,
  onNavigate,
  onSelectIssue,
}: ThreadHoverCardBodyProps): React.JSX.Element {
  const statusMeta = getThreadStatusMeta(status);
  const modelName = rawModelKey?.trim()
    ? formatModelDisplayName(rawModelKey)
    : undefined;
  const modelBrand = inferModelBrand(rawModelKey, harness);
  const RuntimeIcon = resolveRuntimeIcon(target, fallbackTargetName);

  const visibleSubagents = subagents.slice(0, 3);
  const hiddenSubagentCount = Math.max(0, subagents.length - 3);

  const metaItems: React.ReactNode[] = [];
  if (projectName) {
    metaItems.push(
      <span
        key="project"
        className="inline-flex min-w-0 max-w-[130px] items-center gap-1"
      >
        <FolderGit2 className="size-3 shrink-0 text-muted-foreground-2" />
        <span className="truncate">{projectName}</span>
      </span>,
    );
  }
  const runtimeBadge = (
    <TargetRuntimeBadge target={target} fallbackName={fallbackTargetName} />
  );
  if (target || fallbackTargetName) {
    metaItems.push(
      <React.Fragment key="runtime">{runtimeBadge}</React.Fragment>,
    );
  }
  if (modelName || harness) {
    metaItems.push(
      <span key="model" className="inline-flex min-w-0 items-center gap-1">
        <ModelLogo
          maker={modelBrand}
          model={rawModelKey}
          size={12}
          mono
          className="shrink-0 text-muted-foreground-1"
        />
        {modelName && (
          <span className="max-w-[145px] truncate text-muted-foreground-1">
            {modelName}
          </span>
        )}
      </span>,
    );
  }

  return (
    <>
      {/* Header: subtle status + code + optional Captain tag, title, flat metadata */}
      <div className="flex flex-col gap-2 px-4 py-3.5">
        <div className="flex items-center justify-between gap-2">
          <div className="flex min-w-0 items-center gap-1.5 text-caption text-muted-foreground-2">
            <FleetStatusGlyph status={status} size={10} />
            <span className="shrink-0 font-mono font-medium text-muted-foreground-1 tabular-nums">
              {code}
            </span>
            <span aria-hidden="true" className="text-muted-foreground-3">
              ·
            </span>
            <span className="truncate">{statusMeta.label}</span>
          </div>
          {isCaptain && (
            <span className="shrink-0 text-micro font-medium text-muted-foreground-2">
              Captain
            </span>
          )}
        </div>

        <a
          href={href}
          onClick={onNavigate}
          className="line-clamp-2 text-[13.5px] leading-snug font-semibold tracking-[-0.01em] text-foreground outline-none hover:underline"
        >
          {title}
        </a>

        {metaItems.length > 0 && (
          <div className="flex flex-wrap items-center gap-x-1.5 gap-y-1 text-micro text-muted-foreground-2">
            {metaItems.map((item, idx) => (
              <React.Fragment key={idx}>
                {idx > 0 && (
                  <span aria-hidden="true" className="text-muted-foreground-3">
                    ·
                  </span>
                )}
                {item}
              </React.Fragment>
            ))}
          </div>
        )}
      </div>

      {/* Issues section */}
      {issues && issues.length > 0 && (
        <div className="border-t-[0.5px] border-border-1/70 px-4 py-3">
          <div className="mb-2 text-caption font-medium text-muted-foreground-2">
            Issues
          </div>
          <div className="flex flex-col gap-1.5">
            {issues.slice(0, 4).map((iss) => {
              const issStatus = resolveEffectiveIssueStatus(iss);
              return (
                <div
                  key={iss.id}
                  className="flex items-center gap-1.5 text-caption"
                >
                  <IssueStatusGlyph status={issStatus} size={13} />
                  <span className="shrink-0 font-mono text-[11px] font-medium text-muted-foreground-2 tabular-nums">
                    {iss.code}
                  </span>
                  {onSelectIssue ? (
                    <Pressable
                      type="button"
                      onClick={(e) => {
                        e.preventDefault();
                        e.stopPropagation();
                        onSelectIssue(iss);
                      }}
                      className="min-w-0 flex-1 cursor-pointer truncate text-left text-foreground outline-none hover:underline focus-visible:ring-0"
                    >
                      {iss.title}
                    </Pressable>
                  ) : (
                    <span className="min-w-0 flex-1 truncate text-foreground">
                      {iss.title}
                    </span>
                  )}
                </div>
              );
            })}
            {issues.length > 4 && (
              <span className="text-micro text-muted-foreground-3 tabular-nums">
                {issues.length - 4} more
              </span>
            )}
          </div>
        </div>
      )}

      {/* Subagents section: active first, two-line rows */}
      <div className="border-t-[0.5px] border-border-1/70 px-4 py-3">
        <div className="mb-2 flex items-center justify-between gap-2">
          <span className="text-caption font-medium text-muted-foreground-2">
            Subagents
          </span>
          {!subagentsLoading && subagents.length > 0 && (
            <span className="text-micro text-muted-foreground-3 tabular-nums">
              {subagents.length}
            </span>
          )}
        </div>

        {subagentsLoading ? (
          <div className="flex flex-col gap-2.5 py-0.5" aria-hidden="true">
            <div className="flex flex-col gap-1">
              <Skeleton className="h-3.5 w-4/5 rounded-[3px]" />
              <Skeleton className="ml-5 h-3 w-3/5 rounded-[3px]" />
            </div>
            <div className="flex flex-col gap-1">
              <Skeleton className="h-3.5 w-3/4 rounded-[3px]" />
              <Skeleton className="ml-5 h-3 w-1/2 rounded-[3px]" />
            </div>
          </div>
        ) : visibleSubagents.length > 0 ? (
          <div className="flex flex-col gap-2">
            {visibleSubagents.map((sub) => {
              const active = isTaskActive({
                status: sub.status,
              } as BackgroundTask);
              return (
                <div
                  key={sub.id}
                  data-slot="subagent-summary-row"
                  data-subagent-status={sub.status}
                  className="flex flex-col gap-0.5"
                >
                  <div className="flex items-center gap-1.5 text-caption">
                    <span className="grid size-3.5 shrink-0 place-items-center">
                      {active ? (
                        <DotGridLoader
                          shape="sweep_3x3"
                          size={10}
                          label="Running"
                          className="text-foreground/75"
                        />
                      ) : sub.status === "error" ? (
                        <span className="size-1.5 rounded-full bg-destructive" />
                      ) : RuntimeIcon ? (
                        <RuntimeIcon className="size-3 text-muted-foreground-2" />
                      ) : (
                        <span
                          className={cn(
                            "size-1.5 rounded-full",
                            sub.status === "completed"
                              ? "bg-success"
                              : "bg-muted-foreground-3",
                          )}
                        />
                      )}
                    </span>
                    <span className="min-w-0 flex-1 truncate font-medium text-foreground">
                      {sub.title}
                    </span>
                  </div>
                  <div className="flex items-center gap-1 pl-5 text-micro text-muted-foreground-2">
                    {sub.model && (
                      <>
                        <ModelLogo
                          maker={sub.modelBrand}
                          model={sub.model}
                          size={11}
                          mono
                          className="shrink-0 text-muted-foreground-2"
                        />
                        <span className="min-w-0 truncate">{sub.model}</span>
                        <span
                          aria-hidden="true"
                          className="text-muted-foreground-3"
                        >
                          ·
                        </span>
                      </>
                    )}
                    <span className="shrink-0 tabular-nums">
                      Subagent {sub.index}
                    </span>
                    {sub.durationMs !== undefined && (
                      <>
                        <span
                          aria-hidden="true"
                          className="text-muted-foreground-3"
                        >
                          ·
                        </span>
                        <span className="shrink-0 tabular-nums">
                          {formatDuration(sub.durationMs)}
                        </span>
                      </>
                    )}
                  </div>
                </div>
              );
            })}
            {hiddenSubagentCount > 0 && (
              <span className="pl-5 text-micro text-muted-foreground-3 tabular-nums">
                {hiddenSubagentCount} more
              </span>
            )}
          </div>
        ) : (
          <p className="text-micro text-muted-foreground-3">No subagents</p>
        )}
      </div>
    </>
  );
}
