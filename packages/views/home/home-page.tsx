import * as React from "react";
import { CLOUD_AUTO_TARGET_ID } from "../common/cloud-target";
import {
  AlertTriangle,
  Check,
  ChevronDown,
  Cloud,
  Container,
  Folder,
  FolderGit2,
  GitBranch,
  GitFork,
  Laptop,
  Lock,
  MonitorSmartphone,
  Plus,
  Server,
  Settings2,
  Sliders,
  Sparkles,
  Users,
  X,
} from "lucide-react";
import {
  EMPTY_ATTACHMENTS,
  NEW_THREAD_DRAFT_KEY,
  useBootstrap,
  useComposerStore,
  useCreateThread,
  useMachines,
  useMachinesConfig,
  useModels,
  useProjects,
  useShellStore,
  useTargetGit,
  useTargets,
  type ExecutionTarget,
  type MachineView,
  type ModelCatalogEntry,
  type Project,
} from "@ton618/core";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuSub,
  DropdownMenuSubContent,
  DropdownMenuSubTrigger,
  DropdownMenuTrigger,
  PixelStarfield,
  Popover,
  PopoverContent,
  PopoverTrigger,
  Skeleton,
  Ton618Mark,
  Tooltip,
  TooltipContent,
  TooltipTrigger,
  cn,
  toast,
} from "@ton618/ui";
import {
  FundingSheet,
  useFundingGate,
  type FundingNeed,
} from "../billing/funding-sheet";
import { HARNESS_META, compactPath } from "../common/format";
import {
  findModelEntry,
  isModelSelectable,
  pickCompatibleModel,
} from "../model-picker/model-compat";
import { ComposerCard } from "../composer/composer-card";
import {
  hasLeadingPlanToken,
  prependLeadingPlanToken,
  stripLeadingPlanToken,
  type ComposerSubmitMeta,
} from "../composer/composer-logic";
import { useNavigation } from "../navigation";
import { BranchPicker, type BranchPickerSelection } from "../git/branch-picker";
import {
  availableProviders,
  isMachineAwake,
  resolveDisplayStatus,
  resolveSizeOptions,
} from "../machines/machine-model";
import { MachineStatusDot, MachineStatusLabel } from "../machines/machine-status";
import { NewMachineDialog } from "../machines/new-machine-dialog";
import { AddDeviceDialog } from "../machines/devices-section";
import { getDevboxSubtitle } from "../devboxes/devbox-utils";
import { AddProjectDialog } from "../projects/add-project-dialog";
import { TopBar } from "../shell/topbar";


function TargetKindIcon({
  kind,
  className,
}: {
  kind: ExecutionTarget["kind"];
  className?: string;
}): React.JSX.Element {
  switch (kind) {
    case "ssh":
      return <Server className={className} />;
    case "docker":
      return <Container className={className} />;
    case "local":
    default:
      return <Laptop className={className} />;
  }
}

function targetStatusDotClass(status: ExecutionTarget["status"]): string {
  switch (status) {
    case "online":
      return "bg-success";
    case "probing":
      return "animate-pulse bg-muted-foreground-2";
    case "error":
      return "bg-destructive";
    case "offline":
    case "unknown":
    default:
      return "bg-muted-foreground-3";
  }
}

export function HomePage(): React.JSX.Element {
  const nav = useNavigation();
  const bootstrapQuery = useBootstrap();
  const projectsQuery = useProjects();
  const targetsQuery = useTargets();
  const machinesQuery = useMachines();
  const machinesConfigQuery = useMachinesConfig();
  const modelsQuery = useModels();
  const createThread = useCreateThread();
  const fundingGate = useFundingGate();

  const draft = useComposerStore(
    (s) => s.draftsByThread[NEW_THREAD_DRAFT_KEY] ?? "",
  );
  const setDraft = useComposerStore((s) => s.setDraft);
  const clearDraft = useComposerStore((s) => s.clearDraft);
  const harness = useComposerStore((s) => s.harness);
  const setHarness = useComposerStore((s) => s.setHarness);
  const modelKey = useComposerStore((s) => s.modelKey);
  const routeId = useComposerStore((s) => s.routeId);
  const setModel = useComposerStore((s) => s.setModel);
  const effort = useComposerStore((s) => s.effort);
  const setEffort = useComposerStore((s) => s.setEffort);
  const fastMode = useComposerStore((s) => s.fastMode);
  const setFastMode = useComposerStore((s) => s.setFastMode);
  const planMode = useComposerStore((s) => s.planMode);
  const setPlanMode = useComposerStore((s) => s.setPlanMode);
  const permissionMode = useComposerStore((s) => s.permissionMode);
  const setPermissionMode = useComposerStore((s) => s.setPermissionMode);
  const favorites = useComposerStore((s) => s.favorites);
  const attachments = useComposerStore(
    (s) => s.attachmentsByThread[NEW_THREAD_DRAFT_KEY] ?? EMPTY_ATTACHMENTS,
  );
  const addAttachment = useComposerStore((s) => s.addAttachment);
  const removeAttachment = useComposerStore((s) => s.removeAttachment);
  const clearAttachments = useComposerStore((s) => s.clearAttachments);
  const selectedProjectId = useComposerStore((s) => s.selectedProjectId);
  const setSelectedProjectId = useComposerStore((s) => s.setSelectedProjectId);
  const selectedTargetId = useComposerStore((s) => s.selectedTargetId);
  const setSelectedTargetId = useComposerStore((s) => s.setSelectedTargetId);
  const selectedBranch = useComposerStore((s) => s.selectedBranch);
  const setSelectedBranch = useComposerStore((s) => s.setSelectedBranch);

  const welcomeDismissed = useShellStore((s) => s.welcomeDismissed);
  const setWelcomeDismissed = useShellStore((s) => s.setWelcomeDismissed);

  const [createWorktree, setCreateWorktree] = React.useState(false);
  const [branchPickerOpen, setBranchPickerOpen] = React.useState(false);
  const [addProjectOpen, setAddProjectOpen] = React.useState(false);
  const [newMachineOpen, setNewMachineOpen] = React.useState(false);
  const [addDeviceOpen, setAddDeviceOpen] = React.useState(false);
  const [targetMenuOpen, setTargetMenuOpen] = React.useState(false);
  // A machine picked before its execution target exists (just created) is tracked by id.
  const [machineChoice, setMachineChoice] = React.useState<string | null>(null);
  const [cloudSizeChoice, setCloudSizeChoice] = React.useState<string | null>(
    null,
  );
  const [visibilityChoice, setVisibilityChoice] = React.useState<
    "workspace" | "private" | null
  >(null);
  const [fundingOpen, setFundingOpen] = React.useState(false);
  const [fundingNeeds, setFundingNeeds] = React.useState<FundingNeed[]>([
    "machine",
  ]);
  const pendingSubmitRef = React.useRef<{
    text: string;
    meta?: ComposerSubmitMeta;
  } | null>(null);

  const workspace = bootstrapQuery.data?.workspace;
  const allowPrivateThreads = workspace?.allowPrivateThreads !== false;
  const defaultVisibility: "workspace" | "private" =
    workspace?.defaultThreadVisibility === "private" ? "private" : "workspace";
  const threadVisibility: "workspace" | "private" = allowPrivateThreads
    ? (visibilityChoice ?? defaultVisibility)
    : "workspace";

  const projects = (projectsQuery.data ?? []).filter((p) => !p.archived);
  const allTargets = targetsQuery.data ?? [];
  // Cloud machines are listed from /machines (with their lifecycle); devboxes are Local + SSH only.
  const targets = allTargets.filter((t) => !t.machineId && t.kind !== "docker");
  const defaultLocalTarget = targets.find((t) => t.isDefault) ?? targets[0];
  const machines = (machinesQuery.data ?? []).filter((m) => !m.optimistic);
  const models = modelsQuery.data ?? [];

  const machinesConfig = machinesConfigQuery.data;
  const machinesEnabled = Boolean(machinesConfig?.enabled);

  const defaultCloudProvider = React.useMemo(() => {
    const avail = availableProviders(machinesConfig?.providers ?? []);
    return (
      avail.find((p) => p.id === machinesConfig?.defaultProvider) ??
      avail.find((p) => p.isDefault) ??
      avail[0]
    );
  }, [machinesConfig?.providers, machinesConfig?.defaultProvider]);

  const cloudSizeOptions = React.useMemo(
    () => resolveSizeOptions(machinesConfig?.sizes ?? [], defaultCloudProvider),
    [machinesConfig?.sizes, defaultCloudProvider],
  );

  const hasUnlockedCloudSize = React.useMemo(
    () => cloudSizeOptions.some((o) => !o.disabled),
    [cloudSizeOptions],
  );

  const defaultCloudSize = React.useMemo(() => {
    const open = cloudSizeOptions.filter((o) => !o.disabled);
    if (open.some((o) => o.size.id === "large")) return "large";
    if (open.length > 0) return open[open.length - 1]!.size.id;
    return (
      cloudSizeOptions.find((o) => o.size.id === "small")?.size.id ??
      cloudSizeOptions[0]?.size.id ??
      "small"
    );
  }, [cloudSizeOptions]);

  const selectedCloudSize =
    cloudSizeChoice &&
    cloudSizeOptions.some((o) => o.size.id === cloudSizeChoice)
      ? cloudSizeChoice
      : defaultCloudSize;
  const selectedCloudSizeOption = cloudSizeOptions.find(
    (o) => o.size.id === selectedCloudSize,
  );

  const selectedMachine = React.useMemo<MachineView | undefined>(() => {
    if (machineChoice) {
      const chosen = machines.find((m) => m.id === machineChoice);
      if (chosen) return chosen;
    }
    if (!selectedTargetId || selectedTargetId === CLOUD_AUTO_TARGET_ID) {
      return undefined;
    }
    const target = allTargets.find((t) => t.id === selectedTargetId);
    return target?.machineId
      ? machines.find((m) => m.id === target.machineId)
      : machines.find((m) => m.targetId === selectedTargetId);
  }, [allTargets, machineChoice, machines, selectedTargetId]);

  const explicitLocalTarget = React.useMemo(() => {
    if (selectedMachine) return undefined;
    if (!selectedTargetId || selectedTargetId === CLOUD_AUTO_TARGET_ID) {
      return undefined;
    }
    return targets.find((t) => t.id === selectedTargetId);
  }, [selectedMachine, selectedTargetId, targets]);

  // Default straight to Cloud auto-provision when cloud machines are enabled and no
  // local/SSH target or specific machine was explicitly chosen.
  const isCloudAuto =
    machinesEnabled && !selectedMachine && !explicitLocalTarget;

  const machineTarget = selectedMachine?.targetId
    ? allTargets.find((t) => t.id === selectedMachine.targetId)
    : undefined;
  // Git on a sleeping machine would wake nothing and just fail: only ask while it is awake.
  const machineAwake = selectedMachine
    ? isMachineAwake(resolveDisplayStatus(selectedMachine))
    : false;

  const selectedProject = React.useMemo(
    () => projects.find((p) => p.id === selectedProjectId) ?? null,
    [projects, selectedProjectId],
  );

  // Auto-resolve target: cloud-auto -> undefined, machine -> machineTarget, explicit local -> project's target -> default local
  const activeTarget = React.useMemo(() => {
    if (isCloudAuto) return undefined;
    if (selectedMachine) return machineTarget;
    if (explicitLocalTarget) return explicitLocalTarget;
    if (selectedProject) {
      const projTarget = targets.find((t) => t.id === selectedProject.targetId);
      if (projTarget) return projTarget;
    }
    return defaultLocalTarget;
  }, [
    isCloudAuto,
    selectedMachine,
    machineTarget,
    explicitLocalTarget,
    selectedProject,
    targets,
    defaultLocalTarget,
  ]);

  // A project's cwd is a path on the project's own target. On any other target (e.g. a
  // Cloud Devbox picked for a local project) it doesn't exist, so use that target's default.
  const projectOnActiveTarget = Boolean(
    selectedProject && activeTarget && selectedProject.targetId === activeTarget.id,
  );
  const effectiveCwd = isCloudAuto
    ? ""
    : (projectOnActiveTarget ? selectedProject?.cwd : "") ||
      activeTarget?.defaultCwd ||
      "";
  const gitQuery = useTargetGit(activeTarget?.id, effectiveCwd, {
    enabled:
      !isCloudAuto &&
      Boolean(activeTarget?.id && effectiveCwd) &&
      (!selectedMachine || machineAwake),
  });

  // Plain folders (no git) get no branch and no worktree option at all.
  const isFolder = !isCloudAuto && gitQuery.data?.isRepo === false;
  const folderName = effectiveCwd
    ? effectiveCwd.replace(/\/+$/, "").split("/").pop() || effectiveCwd
    : "";
  const currentBranch = isFolder
    ? ""
    : selectedBranch ||
      gitQuery.data?.branch ||
      selectedProject?.defaultBranch ||
      "main";

  const runsOnCloudSelected = isCloudAuto || Boolean(selectedMachine);
  const billingAccount = fundingGate.account;
  const showCloudCreditsHint = Boolean(
    runsOnCloudSelected &&
      billingAccount &&
      billingAccount.outOfCreditsPolicy !== "allow_overdraft" &&
      (billingAccount.outOfCredits ||
        (billingAccount.planId === "free" && billingAccount.balanceMicros <= 0)),
  );

  const handleSelectProject = (project: Project | null) => {
    if (!project) {
      setSelectedProjectId(null);
      setSelectedBranch(null);
      return;
    }
    setSelectedProjectId(project.id);
    if (!selectedMachine && !isCloudAuto) {
      // A cloud project (no device) runs on a cloud machine.
      setSelectedTargetId(project.targetId || CLOUD_AUTO_TARGET_ID);
    }
    setSelectedBranch(project.defaultBranch ?? null);
    if (project.defaultHarness) {
      setHarness(project.defaultHarness);
    }
    if (project.defaultModelKey && project.defaultRouteId) {
      setModel(project.defaultModelKey, project.defaultRouteId);
    }
  };

  const handleSelectModel = (entry: ModelCatalogEntry) => {
    setModel(entry.key, entry.routeId);
  };

  const selectCloudAuto = (sizeId?: string) => {
    setMachineChoice(null);
    setSelectedTargetId(CLOUD_AUTO_TARGET_ID);
    if (sizeId) setCloudSizeChoice(sizeId);
  };

  const selectTarget = (target: ExecutionTarget) => {
    setMachineChoice(null);
    setSelectedTargetId(target.id);
  };

  const selectMachine = (machine: Pick<MachineView, "id" | "targetId">) => {
    setMachineChoice(machine.id);
    setSelectedTargetId(machine.targetId ?? null);
  };

  const submitThread = React.useCallback(
    async (
      text: string,
      meta?: ComposerSubmitMeta,
      opts?: { skipFundingCheck?: boolean },
    ) => {
      if (!isCloudAuto && !activeTarget && !selectedMachine) {
        toast.error("No machine available. Add one on the Devices page first.");
        return;
      }

      // Strict harness compatibility: never send e.g. a DeepSeek route to Codex.
      const current = findModelEntry(models, modelKey, routeId);
      const resolvedModel =
        current && isModelSelectable(current, harness)
          ? current
          : pickCompatibleModel(models, harness, { modelKey, routeId }, favorites);
      if (models.length > 0 && !resolvedModel) {
        toast.error(
          `No model available for ${HARNESS_META[harness].label}. Add one in Settings → Models.`,
        );
        return;
      }
      if (
        resolvedModel &&
        (resolvedModel.key !== modelKey || resolvedModel.routeId !== routeId)
      ) {
        setModel(resolvedModel.key, resolvedModel.routeId);
      }

      const runsOnCloud = isCloudAuto || Boolean(selectedMachine);
      const usesOfficialModel =
        resolvedModel?.routeKind === "official" || routeId === "official";

      if (!opts?.skipFundingCheck) {
        const needs = fundingGate.checkFunding({
          runsOnCloud,
          usesOfficialModel,
        });
        if (
          needs.length === 0 &&
          isCloudAuto &&
          selectedCloudSizeOption?.disabled
        ) {
          needs.push("machine");
        }
        if (needs.length > 0) {
          pendingSubmitRef.current = { text, meta };
          setFundingNeeds(needs);
          setFundingOpen(true);
          return;
        }
      }

      const skillAttachments = (meta?.skills ?? []).map((sk) => ({
        id: `skill:${sk.name}`,
        kind: "skill" as const,
        name: sk.name,
        path: sk.path,
      }));
      const outgoingAttachments = [
        ...attachments.filter((a) => a.kind !== "skill"),
        ...skillAttachments,
      ];

      const initialMessage =
        text.trim() ||
        (attachments.some((a) => a.kind === "image")
          ? "See attached image."
          : attachments.length > 0
            ? "See attached file."
            : "");

      const effectivePlanMode = meta?.planMode ?? false;

      try {
        const thread = await createThread.mutateAsync({
          projectId: selectedProject?.id,
          runOn: isCloudAuto ? "cloud" : "target",
          machineSize: isCloudAuto ? selectedCloudSize : undefined,
          targetId: isCloudAuto ? undefined : activeTarget?.id,
          // A sleeping machine is fine: it wakes when the first turn starts.
          machineId: isCloudAuto ? undefined : selectedMachine?.id,
          visibility: threadVisibility,
          cwd: isCloudAuto ? undefined : effectiveCwd || undefined,
          branch: isCloudAuto
            ? selectedProject?.defaultBranch || undefined
            : currentBranch || undefined,
          createWorktree: !isCloudAuto && createWorktree && !isFolder,
          harness,
          modelKey: resolvedModel?.key || modelKey || "claude-sonnet-4-5",
          routeId: resolvedModel?.routeId || routeId || "default",
          effort,
          fastMode,
          planMode: effectivePlanMode,
          permissionMode,
          initialMessage,
          attachments:
            outgoingAttachments.length > 0 ? outgoingAttachments : undefined,
        });
        pendingSubmitRef.current = null;
        clearDraft(NEW_THREAD_DRAFT_KEY);
        clearAttachments(NEW_THREAD_DRAFT_KEY);
        setPlanMode(false);
        nav.push(`/threads/${thread.id}`);
      } catch (err) {
        toast.error(
          err instanceof Error ? err.message : "Couldn't create thread",
        );
      }
    },
    [
      activeTarget,
      attachments,
      clearAttachments,
      clearDraft,
      createThread,
      createWorktree,
      currentBranch,
      effectiveCwd,
      effort,
      fastMode,
      favorites,
      fundingGate,
      harness,
      isCloudAuto,
      isFolder,
      modelKey,
      models,
      nav,
      permissionMode,
      routeId,
      selectedCloudSize,
      selectedCloudSizeOption?.disabled,
      selectedMachine,
      selectedProject?.defaultBranch,
      selectedProject?.id,
      setModel,
      setPlanMode,
      threadVisibility,
    ],
  );

  const handleSubmit = (text: string, meta?: ComposerSubmitMeta) => {
    void submitThread(text, meta);
  };

  return (
    <div
      data-slot="home-page"
      className="relative flex min-h-0 flex-1 flex-col overflow-hidden [background-image:var(--gradient-panel-air)]"
    >
      <PixelStarfield />
      <TopBar transparent bordered={false} className="relative z-10" />

      <div className="relative z-10 flex min-h-0 flex-1 flex-col items-center justify-center overflow-y-auto px-2.5 sm:px-4">
        <div className="flex w-full max-w-[712px] flex-col pb-[6dvh] sm:pb-[10dvh]">
          {/* Halftone pixel Ton618 hero mark */}
          <div className="mb-3.5 flex flex-col items-center gap-1.5 text-center sm:mb-5 sm:gap-2">
            <Ton618Mark
              size={44}
              className="text-foreground/90 transition-opacity"
            />
            {!welcomeDismissed && (
              <p className="text-caption text-muted-foreground-2">
                What are we building today?
              </p>
            )}
          </div>

          {/* Top Selector Strip */}
          <div className="flex min-h-8 flex-wrap items-center gap-1 px-0.5 pb-1.5 sm:gap-1.5 sm:px-1">
            {/* ProjectSelect */}
            <DropdownMenu>
              <DropdownMenuTrigger
                render={
                  <button
                    type="button"
                    data-slot="project-select"
                    className="inline-flex h-7 max-w-[165px] cursor-pointer items-center gap-1.5 rounded-md px-2 text-caption font-medium text-foreground/90 transition-colors outline-none hover:bg-secondary hover:text-foreground sm:max-w-[220px]"
                  />
                }
              >
                <FolderGit2 className="size-3.5 shrink-0 text-muted-foreground-1" />
                <span className="truncate">
                  {selectedProject ? selectedProject.name : "No project"}
                </span>
                <ChevronDown className="size-3 shrink-0 text-muted-foreground-2" />
              </DropdownMenuTrigger>

              <DropdownMenuContent align="start" className="w-64">
                <DropdownMenuLabel>Project</DropdownMenuLabel>
                <DropdownMenuItem onClick={() => handleSelectProject(null)}>
                  <span className="flex-1 text-muted-foreground-1">
                    No project (target default dir)
                  </span>
                  {!selectedProject && <Check className="size-3.5 text-primary" />}
                </DropdownMenuItem>

                {projects.length > 0 && <DropdownMenuSeparator />}

                {projects.map((project) => (
                  <DropdownMenuItem
                    key={project.id}
                    onClick={() => handleSelectProject(project)}
                    className="flex items-start gap-2"
                  >
                    <FolderGit2 className="mt-0.5 size-3.5 shrink-0 text-muted-foreground-2" />
                    <div className="flex min-w-0 flex-1 flex-col">
                      <span className="truncate font-medium text-foreground">
                        {project.name}
                      </span>
                      <span className="truncate font-mono text-[10px] text-muted-foreground-2">
                        {compactPath(project.cwd)}
                      </span>
                    </div>
                    {selectedProject?.id === project.id && (
                      <Check className="mt-0.5 size-3.5 shrink-0 text-primary" />
                    )}
                  </DropdownMenuItem>
                ))}

                <DropdownMenuSeparator />
                <DropdownMenuItem onClick={() => setAddProjectOpen(true)}>
                  <Plus className="size-3.5 text-primary" />
                  <span className="font-medium text-primary-ink">
                    Add project
                  </span>
                </DropdownMenuItem>
              </DropdownMenuContent>
            </DropdownMenu>

            {/* TargetSelect — compact Machine menu with Cloud & Other devices flyouts */}
            <DropdownMenu open={targetMenuOpen} onOpenChange={setTargetMenuOpen}>
              <DropdownMenuTrigger
                render={
                  <button
                    type="button"
                    data-slot="target-select"
                    className="inline-flex h-7 max-w-[205px] cursor-pointer items-center gap-1.5 rounded-md px-2 text-caption font-medium text-foreground/90 transition-colors outline-none hover:bg-secondary hover:text-foreground sm:max-w-[250px]"
                  />
                }
              >
                {machinesConfigQuery.isLoading && !explicitLocalTarget && !selectedMachine ? (
                  <>
                    <Cloud className="size-3.5 shrink-0 text-muted-foreground-2" />
                    <Skeleton className="h-3.5 w-14" />
                  </>
                ) : isCloudAuto ? (
                  <>
                    <Cloud className="size-3.5 shrink-0 text-foreground/80" />
                    <span className="truncate">
                      Cloud
                      {selectedCloudSizeOption &&
                      cloudSizeOptions[0] &&
                      selectedCloudSizeOption.size.id !== cloudSizeOptions[0].size.id
                        ? ` · ${selectedCloudSizeOption.size.label}`
                        : ""}
                    </span>
                  </>
                ) : selectedMachine ? (
                  <>
                    <Cloud className="size-3.5 shrink-0 text-foreground/80" />
                    <span className="truncate">{selectedMachine.name}</span>
                    <MachineStatusDot machine={selectedMachine} />
                  </>
                ) : activeTarget ? (
                  <>
                    <TargetKindIcon
                      kind={activeTarget.kind}
                      className="size-3.5 shrink-0 text-foreground/80"
                    />
                    <span className="truncate">{activeTarget.name}</span>
                    <span
                      data-slot="target-status-dot"
                      aria-label={activeTarget.status}
                      className={cn(
                        "size-1.5 shrink-0 rounded-full",
                        targetStatusDotClass(activeTarget.status),
                      )}
                    />
                  </>
                ) : (
                  <>
                    <Laptop className="size-3.5 shrink-0 text-muted-foreground-2" />
                    <span className="text-muted-foreground-2">
                      Select machine
                    </span>
                  </>
                )}
                <ChevronDown className="size-3 shrink-0 text-muted-foreground-2" />
              </DropdownMenuTrigger>

              <DropdownMenuContent align="start" className="w-60">
                <DropdownMenuLabel>Machine</DropdownMenuLabel>

                {machinesEnabled &&
                  (cloudSizeOptions.length > 0 || machines.length > 0 ? (
                    <DropdownMenuSub>
                      <DropdownMenuSubTrigger
                        onClick={() => {
                          selectCloudAuto();
                          setTargetMenuOpen(false);
                        }}
                      >
                        <Cloud className="size-3.5 shrink-0 text-muted-foreground-1" />
                        <span className="flex-1 truncate font-medium text-foreground">
                          Cloud
                        </span>
                        {selectedMachine ? (
                          <span className="max-w-[84px] truncate text-micro text-muted-foreground-2">
                            {selectedMachine.name}
                          </span>
                        ) : isCloudAuto && selectedCloudSizeOption ? (
                          <span className="text-micro text-muted-foreground-2 tabular-nums">
                            {selectedCloudSizeOption.size.vcpu}c/
                            {selectedCloudSizeOption.size.memoryGb}G
                          </span>
                        ) : null}
                        {(isCloudAuto || Boolean(selectedMachine)) && (
                          <Check className="size-3.5 shrink-0 text-foreground" />
                        )}
                      </DropdownMenuSubTrigger>

                      <DropdownMenuSubContent sideOffset={6} className="w-64">
                        {cloudSizeOptions.length > 0 && (
                          <>
                            <DropdownMenuLabel>Cloud size</DropdownMenuLabel>
                            {cloudSizeOptions.map((opt) => {
                              const active =
                                isCloudAuto && selectedCloudSize === opt.size.id;
                              const lockedOnPaidPlan =
                                opt.disabled && hasUnlockedCloudSize;
                              return (
                                <DropdownMenuItem
                                  key={opt.size.id}
                                  onClick={() => {
                                    if (lockedOnPaidPlan) {
                                      setTargetMenuOpen(false);
                                      setFundingNeeds(["machine"]);
                                      setFundingOpen(true);
                                      return;
                                    }
                                    selectCloudAuto(opt.size.id);
                                  }}
                                  className={cn(
                                    opt.disabled && "text-muted-foreground-2",
                                  )}
                                >
                                  {opt.disabled ? (
                                    <Lock className="size-3.5 shrink-0 text-muted-foreground-3" />
                                  ) : (
                                    <Cloud className="size-3.5 shrink-0 text-muted-foreground-2" />
                                  )}
                                  <span className="font-medium">
                                    {opt.size.label}
                                  </span>
                                  <span className="ml-auto text-micro text-muted-foreground-2 tabular-nums">
                                    {opt.size.vcpu} vCPU · {opt.size.memoryGb} GB
                                  </span>
                                  {active && (
                                    <Check className="size-3.5 shrink-0 text-foreground" />
                                  )}
                                </DropdownMenuItem>
                              );
                            })}
                          </>
                        )}

                        {machines.length > 0 && (
                          <>
                            {cloudSizeOptions.length > 0 && (
                              <DropdownMenuSeparator />
                            )}
                            <DropdownMenuLabel>
                              Existing cloud machines
                            </DropdownMenuLabel>
                            {machines.map((machine) => (
                              <DropdownMenuItem
                                key={machine.id}
                                onClick={() => selectMachine(machine)}
                                className="flex items-start gap-2 py-1.5"
                              >
                                <Cloud className="mt-0.5 size-3.5 shrink-0 text-muted-foreground-1" />
                                <div className="flex min-w-0 flex-1 flex-col">
                                  <span className="truncate font-medium text-foreground">
                                    {machine.name}
                                  </span>
                                  <MachineStatusLabel
                                    machine={machine}
                                    className="text-micro text-muted-foreground-2"
                                  />
                                </div>
                                {selectedMachine?.id === machine.id && (
                                  <Check className="mt-0.5 size-3.5 shrink-0 text-foreground" />
                                )}
                              </DropdownMenuItem>
                            ))}
                          </>
                        )}

                        <DropdownMenuSeparator />
                        <DropdownMenuItem
                          onClick={() => setNewMachineOpen(true)}
                        >
                          <Plus className="size-3.5 text-muted-foreground-1" />
                          <span>New cloud machine…</span>
                        </DropdownMenuItem>
                      </DropdownMenuSubContent>
                    </DropdownMenuSub>
                  ) : (
                    <DropdownMenuItem onClick={() => selectCloudAuto()}>
                      <Cloud className="size-3.5 shrink-0 text-muted-foreground-1" />
                      <span className="flex-1 font-medium text-foreground">
                        Cloud
                      </span>
                      {isCloudAuto && (
                        <Check className="size-3.5 shrink-0 text-foreground" />
                      )}
                    </DropdownMenuItem>
                  ))}

                {targets.length === 0 && !targetsQuery.isLoading ? (
                  // No device yet: one quiet entry that opens Add a device.
                  <DropdownMenuItem
                    data-slot="add-device-entry"
                    onClick={() => {
                      setTargetMenuOpen(false);
                      setAddDeviceOpen(true);
                    }}
                  >
                    <MonitorSmartphone className="size-3.5 shrink-0 text-muted-foreground-1" />
                    <span className="flex-1 truncate text-foreground">Add a device</span>
                    <Plus className="size-3.5 shrink-0 text-muted-foreground-2" />
                  </DropdownMenuItem>
                ) : (
                  <DropdownMenuSub>
                    <DropdownMenuSubTrigger>
                      <MonitorSmartphone className="size-3.5 shrink-0 text-muted-foreground-1" />
                      <span className="flex-1 truncate text-foreground">
                        Other devices
                      </span>
                      {!isCloudAuto && !selectedMachine && activeTarget && (
                        <Check className="size-3.5 shrink-0 text-foreground" />
                      )}
                      <span className="text-caption text-muted-foreground-2 tabular-nums">
                        {targets.length}
                      </span>
                    </DropdownMenuSubTrigger>

                    <DropdownMenuSubContent sideOffset={6} className="w-64">
                      {targets.map((target) => {
                        const isSelected =
                          !isCloudAuto &&
                          !selectedMachine &&
                          activeTarget?.id === target.id;
                        return (
                          <DropdownMenuItem
                            key={target.id}
                            onClick={() => selectTarget(target)}
                            className="flex items-start gap-2 py-1.5"
                          >
                            <TargetKindIcon
                              kind={target.kind}
                              className="mt-0.5 size-3.5 shrink-0 text-muted-foreground-2"
                            />
                            <div className="flex min-w-0 flex-1 flex-col">
                              <span className="flex items-center gap-1.5 font-medium text-foreground">
                                <span className="truncate">{target.name}</span>
                                <span
                                  aria-label={target.status}
                                  className={cn(
                                    "size-1.5 shrink-0 rounded-full",
                                    targetStatusDotClass(target.status),
                                  )}
                                />
                              </span>
                              <span className="truncate text-micro text-muted-foreground-2">
                                {getDevboxSubtitle(target)}
                              </span>
                            </div>
                            {isSelected && (
                              <Check className="mt-0.5 size-3.5 shrink-0 text-foreground" />
                            )}
                          </DropdownMenuItem>
                        );
                      })}
                      <DropdownMenuSeparator />
                      <DropdownMenuItem
                        onClick={() => {
                          setTargetMenuOpen(false);
                          setAddDeviceOpen(true);
                        }}
                        className="text-muted-foreground-1 hover:text-foreground"
                      >
                        <Plus className="size-3.5" />
                        <span>Add a device…</span>
                      </DropdownMenuItem>
                      <DropdownMenuItem
                        onClick={() => nav.push("/devices")}
                        className="text-muted-foreground-1 hover:text-foreground"
                      >
                        <Settings2 className="size-3.5" />
                        <span>Manage devices</span>
                      </DropdownMenuItem>
                    </DropdownMenuSubContent>
                  </DropdownMenuSub>
                )}
              </DropdownMenuContent>
            </DropdownMenu>

            {/* Right-aligned Visibility toggle + RepoBranchSelect */}
            <div className="ml-auto flex items-center gap-1">
              {allowPrivateThreads && (
                <Tooltip>
                  <TooltipTrigger
                    render={
                      <button
                        type="button"
                        data-slot="thread-visibility-toggle"
                        aria-pressed={threadVisibility === "private"}
                        onClick={() =>
                          setVisibilityChoice(
                            threadVisibility === "private"
                              ? "workspace"
                              : "private",
                          )
                        }
                        className={cn(
                          "inline-flex h-7 cursor-pointer items-center gap-1.5 rounded-md px-2 text-caption font-medium transition-colors outline-none",
                          threadVisibility === "private"
                            ? "bg-secondary text-foreground"
                            : "text-muted-foreground-1 hover:bg-secondary hover:text-foreground",
                        )}
                      />
                    }
                  >
                    {threadVisibility === "private" ? (
                      <>
                        <Lock className="size-3.5 shrink-0" />
                        <span>Private</span>
                      </>
                    ) : (
                      <>
                        <Users className="size-3.5 shrink-0 text-muted-foreground-2" />
                        <span>Team</span>
                      </>
                    )}
                  </TooltipTrigger>
                  <TooltipContent side="top">
                    {threadVisibility === "private"
                      ? "Private thread — only visible to you"
                      : "Team thread — visible to workspace members"}
                  </TooltipContent>
                </Tooltip>
              )}

              {!isCloudAuto && (
                isFolder ? (
                  <span
                    data-slot="branch-select"
                    title={`${effectiveCwd} is not a git repository`}
                    className="inline-flex h-7 max-w-[200px] items-center gap-1.5 rounded-md px-2 text-caption font-medium text-muted-foreground-1"
                  >
                    <Folder className="size-3.5 shrink-0 text-muted-foreground-2" />
                    <span className="truncate">Folder · {folderName}</span>
                  </span>
                ) : (
                  <Popover open={branchPickerOpen} onOpenChange={setBranchPickerOpen}>
                    <PopoverTrigger
                      render={
                        <button
                          type="button"
                          data-slot="branch-select"
                          className="inline-flex h-7 cursor-pointer items-center gap-1.5 rounded-md px-2 font-mono text-caption font-medium text-muted-foreground-1 transition-colors outline-none hover:bg-secondary hover:text-foreground"
                        />
                      }
                    >
                      {createWorktree ? (
                        <GitFork className="size-3.5 text-primary-ink" />
                      ) : (
                        <GitBranch className="size-3.5 text-muted-foreground-2" />
                      )}
                      <span className="max-w-[110px] truncate sm:max-w-[140px]">
                        {currentBranch}
                      </span>
                      {createWorktree && (
                        <span className="rounded-sm bg-primary-soft px-1 py-px text-[10px] text-primary-ink">
                          worktree
                        </span>
                      )}
                      <ChevronDown className="size-3 text-muted-foreground-2" />
                    </PopoverTrigger>

                    <PopoverContent align="end" sideOffset={6} className="w-80 gap-0 overflow-hidden p-0">
                      <BranchPicker
                        targetId={activeTarget?.id}
                        cwd={effectiveCwd}
                        currentBranch={currentBranch}
                        context="new-thread"
                        onSelect={(sel: BranchPickerSelection) => {
                          setSelectedBranch(sel.branch);
                          setCreateWorktree(sel.mode === "worktree");
                          setBranchPickerOpen(false);
                        }}
                      />
                    </PopoverContent>
                  </Popover>
                )
              )}
            </div>
          </div>

          {showCloudCreditsHint && (
            <div className="flex items-center px-0.5 pb-2 sm:px-1">
              <button
                type="button"
                data-slot="cloud-credits-pill"
                onClick={() => {
                  setFundingNeeds(["machine"]);
                  setFundingOpen(true);
                }}
                className="inline-flex h-6 cursor-pointer items-center gap-1.5 rounded-full border-[0.5px] border-border-2 bg-secondary/75 px-2.5 text-micro font-medium text-muted-foreground-1 transition-colors hover:bg-secondary hover:text-foreground"
              >
                <AlertTriangle className="size-3 shrink-0" />
                <span>
                  {billingAccount?.planId === "free"
                    ? "Free plan · Add credits to start cloud machines"
                    : "Out of credits · Add credits to start cloud machines"}
                </span>
              </button>
            </div>
          )}

          {/* Shared Composer Card */}
          <ComposerCard
            value={draft}
            onChange={(val) => setDraft(NEW_THREAD_DRAFT_KEY, val)}
            onSubmit={handleSubmit}
            onClear={() => {
              clearDraft(NEW_THREAD_DRAFT_KEY);
              clearAttachments(NEW_THREAD_DRAFT_KEY);
            }}
            isSubmitting={createThread.isPending}
            target={activeTarget}
            cwd={effectiveCwd}
            harness={harness}
            onHarnessChange={setHarness}
            modelKey={modelKey}
            routeId={routeId}
            onSelectModel={handleSelectModel}
            effort={effort}
            onEffortChange={setEffort}
            fastMode={fastMode}
            onFastModeChange={setFastMode}
            planMode={planMode}
            onPlanModeChange={setPlanMode}
            permissionMode={permissionMode}
            onPermissionModeChange={setPermissionMode}
            attachments={attachments}
            onAddAttachment={(att) => addAttachment(att, NEW_THREAD_DRAFT_KEY)}
            onRemoveAttachment={(id) => removeAttachment(id, NEW_THREAD_DRAFT_KEY)}
            autoFocus
          />

          {/* Dismissible Welcome Pills */}
          {!welcomeDismissed && (
            <div className="mt-3 flex flex-wrap items-center justify-center gap-1.5 px-1 sm:mt-4">
              {projects.length > 0 ? (
                <>
                  {projects.slice(0, 4).map((project) => (
                    <button
                      key={project.id}
                      type="button"
                      onClick={() => handleSelectProject(project)}
                      className={cn(
                        "inline-flex h-7 cursor-pointer items-center gap-1.5 rounded-full border-[0.5px] px-2.5 text-caption shadow-plate backdrop-blur-[2px] transition-colors",
                        selectedProject?.id === project.id
                          ? "border-primary/35 bg-primary-soft text-primary-ink"
                          : "border-border-2 bg-card/85 text-muted-foreground-1 hover:border-border-3 hover:bg-card hover:text-foreground",
                      )}
                    >
                      <FolderGit2 className="size-3" />
                      <span className="max-w-[140px] truncate">
                        {project.name}
                      </span>
                    </button>
                  ))}
                  <button
                    type="button"
                    onClick={() => {
                      const next = hasLeadingPlanToken(draft)
                        ? stripLeadingPlanToken(draft)
                        : prependLeadingPlanToken(draft);
                      setDraft(NEW_THREAD_DRAFT_KEY, next);
                      setPlanMode(hasLeadingPlanToken(next));
                    }}
                    className={cn(
                      "inline-flex h-7 cursor-pointer items-center gap-1.5 rounded-full border-[0.5px] px-2.5 text-caption shadow-plate backdrop-blur-[2px] transition-colors",
                      hasLeadingPlanToken(draft)
                        ? "border-primary/35 bg-primary-soft text-primary-ink"
                        : "border-border-2 bg-card/85 text-muted-foreground-1 hover:border-border-3 hover:bg-card hover:text-foreground",
                    )}
                  >
                    <Sparkles className="size-3" />
                    <span>Start in Plan Mode</span>
                  </button>
                </>
              ) : (
                <>
                  <button
                    type="button"
                    onClick={() => setAddProjectOpen(true)}
                    className="inline-flex h-7 cursor-pointer items-center gap-1.5 rounded-full border-[0.5px] border-border-2 bg-card/85 px-2.5 text-caption text-muted-foreground-1 shadow-plate backdrop-blur-[2px] transition-colors hover:border-border-3 hover:bg-card hover:text-foreground"
                  >
                    <Plus className="size-3" />
                    <span>Add project</span>
                  </button>
                  <button
                    type="button"
                    onClick={() => nav.push("/devices")}
                    className="inline-flex h-7 cursor-pointer items-center gap-1.5 rounded-full border-[0.5px] border-border-2 bg-card/85 px-2.5 text-caption text-muted-foreground-1 shadow-plate backdrop-blur-[2px] transition-colors hover:border-border-3 hover:bg-card hover:text-foreground"
                  >
                    <Server className="size-3" />
                    <span>Connect SSH Devbox</span>
                  </button>
                  <button
                    type="button"
                    onClick={() => nav.push("/settings/models")}
                    className="inline-flex h-7 cursor-pointer items-center gap-1.5 rounded-full border-[0.5px] border-border-2 bg-card/85 px-2.5 text-caption text-muted-foreground-1 shadow-plate backdrop-blur-[2px] transition-colors hover:border-border-3 hover:bg-card hover:text-foreground"
                  >
                    <Sliders className="size-3" />
                    <span>Configure Magpie / Models</span>
                  </button>
                  <button
                    type="button"
                    onClick={() => {
                      const next = prependLeadingPlanToken(draft);
                      setDraft(NEW_THREAD_DRAFT_KEY, next);
                      setPlanMode(true);
                    }}
                    className="inline-flex h-7 cursor-pointer items-center gap-1.5 rounded-full border-[0.5px] border-border-2 bg-card/85 px-2.5 text-caption text-muted-foreground-1 shadow-plate backdrop-blur-[2px] transition-colors hover:border-border-3 hover:bg-card hover:text-foreground"
                  >
                    <Sparkles className="size-3" />
                    <span>Start in Plan Mode</span>
                  </button>
                </>
              )}

              <button
                type="button"
                onClick={() => setWelcomeDismissed(true)}
                aria-label="Dismiss suggestions"
                className="inline-flex size-6 cursor-pointer items-center justify-center rounded-full text-muted-foreground-3 transition-colors hover:bg-secondary hover:text-muted-foreground-1"
              >
                <X className="size-3" />
              </button>
            </div>
          )}
        </div>
      </div>

      <NewMachineDialog
        open={newMachineOpen}
        onOpenChange={setNewMachineOpen}
        defaultProjectId={selectedProject?.id}
        onCreated={selectMachine}
      />

      <AddDeviceDialog open={addDeviceOpen} onOpenChange={setAddDeviceOpen} />

      <AddProjectDialog
        open={addProjectOpen}
        onOpenChange={setAddProjectOpen}
        defaultTargetId={activeTarget?.id ?? defaultLocalTarget?.id}
        onCreated={(project) => handleSelectProject(project)}
      />

      <FundingSheet
        open={fundingOpen}
        onOpenChange={(open) => {
          setFundingOpen(open);
          if (!open) pendingSubmitRef.current = null;
        }}
        needs={fundingNeeds}
        returnUrl="/new"
        onFunded={() => {
          void machinesConfigQuery.refetch();
          const pending = pendingSubmitRef.current;
          pendingSubmitRef.current = null;
          if (pending) {
            void submitThread(pending.text, pending.meta, {
              skipFundingCheck: true,
            });
          }
        }}
        onSwitchToLocal={
          defaultLocalTarget
            ? () => {
                selectTarget(defaultLocalTarget);
                pendingSubmitRef.current = null;
                toast.success(`Switched to ${defaultLocalTarget.name}`);
              }
            : undefined
        }
      />
    </div>
  );
}
