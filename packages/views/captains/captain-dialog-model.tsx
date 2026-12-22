import * as React from "react";
import { Cloud, Laptop, Server } from "lucide-react";
import type {
  BotConfig,
  CaptainAvatar as CaptainAvatarValue,
  CreateCaptainInput,
  EffortLevel,
  ExecutionTarget,
  HarnessId,
  MachineView,
  ModelCatalogEntry,
  Project,
} from "@ton618/core";
import { cn } from "@ton618/ui";
import { machineStatusMeta } from "../machines/machine-model";
import { isDeviceOnlyProject } from "../projects/project-access-model";

export const NO_PROJECT = "__none__";
export const SAME_AS_CAPTAIN = "__same__";
export const TARGET_PREFIX = "target:";
export const MACHINE_PREFIX = "machine:";
export const DESCRIPTION_MAX = 280;

export const FLAT_SELECT_TRIGGER =
  "cursor-pointer justify-end gap-1.5 border-transparent bg-transparent px-2 py-0 text-caption font-medium text-foreground transition-colors duration-150 hover:bg-secondary/65 data-[popup-open]:bg-secondary/65 focus-visible:border-transparent focus-visible:ring-1 focus-visible:ring-ring/40 [&>svg:last-child]:size-3 [&>svg:last-child]:text-muted-foreground-3";

export function buildCreateCaptainInput(params: {
  name: string;
  description: string;
  avatar: CaptainAvatarValue;
  projectId?: string;
  targetId?: string;
  machineId?: string;
  cwd?: string;
  harness: HarnessId;
  modelKey: string;
  routeId: string;
  effort: EffortLevel;
  fastMode: boolean;
  permissionMode: string;
  botConfig: BotConfig;
}): CreateCaptainInput {
  return {
    name: params.name.trim(),
    description: params.description.trim() || undefined,
    avatar: params.avatar,
    projectId: params.projectId,
    targetId: params.targetId,
    machineId: params.machineId,
    cwd: params.projectId ? undefined : params.cwd,
    harness: params.harness,
    modelKey: params.modelKey || undefined,
    routeId: params.routeId || undefined,
    effort: params.effort,
    fastMode: params.fastMode,
    permissionMode: params.permissionMode,
    soul: undefined,
    crewRules: undefined,
    botConfig: params.botConfig,
  };
}

/** What picking a project changes in the form: the project, its harness, and the runtime
 * (only for a new captain whose runtime the user hasn't chosen). A project created from
 * the picker goes through the same path, so it behaves exactly like picking it. */
export function projectPickPatch(
  project: Pick<Project, "id" | "defaultHarness" | "targetId" | "onlyUserId" | "repoUrl"> | undefined,
  value: string,
  opts: { isEdit: boolean; runtimeTouched: boolean },
): { projectId: string; harness?: HarnessId; runtimeTargetId?: string } {
  return {
    projectId: value,
    harness: project?.defaultHarness || undefined,
    runtimeTargetId:
      project?.targetId && ((!opts.isEdit && !opts.runtimeTouched) || isDeviceOnlyProject(project))
        ? project.targetId
        : undefined,
  };
}

export function isHarnessInstalled(
  target: ExecutionTarget | undefined,
  harness: HarnessId,
): boolean {
  if (!target) return true;
  const probes = Array.isArray(target.harnesses) ? target.harnesses : [];
  if (probes.length === 0) return true; // not probed yet — don't block
  return probes.some((p) => p.harness === harness && p.installed);
}

export function compatibleModel(
  models: ModelCatalogEntry[],
  harness: HarnessId,
): ModelCatalogEntry | undefined {
  // Prefer a model whose route can run; with none, the catalog default (it errors at run time).
  const compatible = models.filter(
    (m) => m.harnesses.includes(harness) && !m.signedOut,
  );
  const runnable = compatible.filter((m) => !m.unavailable);
  const pool = runnable.length > 0 ? runnable : compatible;
  return (
    pool.find((m) => m.featured && !m.older) ??
    pool.find((m) => !m.older) ??
    pool[0]
  );
}

/* -------------------------------------------------------------------------- */
/* Row primitive (hairline-divided min-h-11 rows, label left, control right)  */
/* -------------------------------------------------------------------------- */

export function DialogRow({
  label,
  hint,
  children,
  align = "center",
}: {
  label: string;
  hint?: React.ReactNode;
  children: React.ReactNode;
  align?: "center" | "start";
}): React.JSX.Element {
  return (
    <div
      className={cn(
        "flex min-h-11 justify-between gap-4 py-1.5",
        align === "center" ? "items-center" : "items-start",
      )}
    >
      <div
        className={cn("flex shrink-0 flex-col", align === "start" && "pt-1.5")}
      >
        <span className="text-label font-medium text-foreground">{label}</span>
        {typeof hint === "string" ? (
          <span className="text-micro text-muted-foreground-2">{hint}</span>
        ) : (
          hint
        )}
      </div>
      <div className="flex min-w-0 flex-1 justify-end">{children}</div>
    </div>
  );
}

export function TargetIcon({ kind }: { kind: ExecutionTarget["kind"] }) {
  return kind === "local" ? (
    <Laptop
      className="size-3.5 shrink-0 text-muted-foreground-1"
      aria-hidden="true"
    />
  ) : (
    <Server
      className="size-3.5 shrink-0 text-muted-foreground-1"
      aria-hidden="true"
    />
  );
}

export function renderRuntimeTriggerLabel(
  value: string,
  machines: readonly MachineView[],
  targets: readonly ExecutionTarget[],
  sameFallback?: string,
): React.ReactNode {
  if (value === SAME_AS_CAPTAIN) return sameFallback ?? "Same as captain";
  if (value.startsWith(MACHINE_PREFIX)) {
    const m = machines.find(
      (item) => item.id === value.slice(MACHINE_PREFIX.length),
    );
    if (!m) return "Cloud machine (no longer available)";
    const meta = machineStatusMeta(m);
    return (
      <span className="flex min-w-0 items-center gap-1.5">
        <Cloud
          className="size-3.5 shrink-0 text-muted-foreground-1"
          aria-hidden="true"
        />
        <span className={cn("size-1.5 shrink-0 rounded-full", meta.dotClass)} />
        <span className="truncate">{m.name}</span>
      </span>
    );
  }
  if (value.startsWith(TARGET_PREFIX)) {
    const t = targets.find(
      (item) => item.id === value.slice(TARGET_PREFIX.length),
    );
    if (!t) return "Select runtime";
    return (
      <span className="flex min-w-0 items-center gap-1.5">
        <TargetIcon kind={t.kind} />
        <span className="truncate">{t.name}</span>
      </span>
    );
  }
  return (
    <span className="font-normal text-muted-foreground-2">Select runtime</span>
  );
}
